package panel

import (
	"bytes"
	"encoding/json"
	"errors"
	"html"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skip2/go-qrcode"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
)

// syncConfFailKey — ключ сбоя `awg syncconf` в шве FakeRunner (текст скрипта
// совпадает с Runtime.SyncConf).
func (e *env) syncConfFailKey() string {
	return "bash -c awg syncconf awg0 <(awg-quick strip " +
		filepath.Join(e.dataRoot, "awg0.conf") + ")"
}

// confText читает текущий awg0.conf тестового каталога состояния.
func (e *env) confText(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dataRoot, "awg0.conf"))
	if err != nil {
		t.Fatalf("read awg0.conf: %v", err)
	}
	return string(data)
}

// createClient проходит форму создания и возвращает id (X-Client-Id).
func (e *env) createClient(t *testing.T, sess *http.Cookie, form url.Values) (string, *http.Cookie) {
	t.Helper()
	rec := e.do("POST", "/clients", form, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /clients = %d, want 303; body: %s", rec.Code, rec.Body.String())
	}
	id := rec.Header().Get("X-Client-Id")
	if len(id) != 16 {
		t.Fatalf("X-Client-Id = %q, want 16 hex", id)
	}
	return id, sess
}

// TestClientLifecycleViaHTTP — весь жизненный цикл через HTTP: создание
// (секция появляется в awg0.conf + syncconf), метаданные, disable (peer
// исчез), enable (тот же pubkey, файл байт-в-байт как до disable), delete
// (конфиг чист), bulk и реконсиляция. Мутации — только POST, аноним → логин.
func TestClientLifecycleViaHTTP(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	origConf := e.confText(t)

	// Аноним: мутации и экспорт не доступны (requireAuth).
	if rec := e.do("POST", "/clients", url.Values{"name": {"ghost"}}); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("anon POST /clients = %d loc %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := e.do("GET", "/clients/zip", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("anon GET /clients/zip = %d, want 303 login", rec.Code)
	}

	// Создание.
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}, "notes": {"home"}})
	conf := e.confText(t)
	if !strings.Contains(conf, "AllowedIPs = 10.8.1.1/32") {
		t.Errorf("conf lacks new peer:\n%s", conf)
	}
	if len(e.fakeAWG.SyncConfCalls()) != 1 {
		t.Errorf("syncconf calls = %d, want 1", len(e.fakeAWG.SyncConfCalls()))
	}
	client, found, err := e.st.GetClient(id)
	if err != nil || !found || !client.Enabled || client.Notes != "home" {
		t.Fatalf("stored client = %+v found=%v err=%v", client, found, err)
	}

	// Валидация: пустое имя → 200 со страницей и Errors["name"] (само поле
	// отрисовывает шаблон следующего пакета — контракт §5/раздел Clients),
	// клиент НЕ создаётся.
	clientsBefore, err := e.st.ListClients()
	if err != nil {
		t.Fatal(err)
	}
	rec := e.do("POST", "/clients", url.Values{"name": {"   "}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty name = %d, want 200", rec.Code)
	}
	if rec.Header().Get("X-Client-Id") != "" {
		t.Error("invalid create must not report a client id")
	}
	clientsAfter, err := e.st.ListClients()
	if err != nil {
		t.Fatal(err)
	}
	if len(clientsAfter) != len(clientsBefore) {
		t.Errorf("invalid create stored a client: %d → %d", len(clientsBefore), len(clientsAfter))
	}

	// Метаданные.
	rec = e.do("POST", "/clients/"+id+"/metadata", url.Values{"name": {"alice-2"}, "notes": {"office"}}, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("metadata = %d, body: %s", rec.Code, rec.Body.String())
	}
	client, _, _ = e.st.GetClient(id)
	if client.Name != "alice-2" || client.Notes != "office" {
		t.Errorf("client = %+v", client)
	}
	if !strings.Contains(e.confText(t), "AllowedIPs = 10.8.1.1/32") {
		t.Error("metadata change must not touch the conf")
	}

	// Disable: секция исчезла, запись осталась.
	rec = e.do("POST", "/clients/"+id+"/disable", nil, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("disable = %d", rec.Code)
	}
	if strings.Contains(e.confText(t), "AllowedIPs = 10.8.1.1/32") {
		t.Error("peer still present after disable")
	}
	client, _, _ = e.st.GetClient(id)
	if client.Enabled {
		t.Error("record must stay with enabled=false")
	}

	// Enable: тот же pubkey, файл байт-в-байт как до disable.
	rec = e.do("POST", "/clients/"+id+"/enable", nil, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("enable = %d", rec.Code)
	}
	if e.confText(t) != conf {
		t.Errorf("conf changed across disable/enable:\n--- before ---\n%s--- after ---\n%s", conf, e.confText(t))
	}

	// Bulk disable двух клиентов (второй создаём напрямую в store — уже есть).
	rec = e.do("POST", "/clients/bulk", url.Values{"action": {"disable"}, "id": {id}}, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("bulk = %d", rec.Code)
	}
	flash := rec.Result().Cookies()
	_ = flash
	client, _, _ = e.st.GetClient(id)
	if client.Enabled {
		t.Error("bulk disable not applied")
	}
	// Невалидное действие → flash ошибки, 303, состояние не тронуто.
	rec = e.do("POST", "/clients/bulk", url.Values{"action": {"obliterate"}, "id": {id}}, sess)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("invalid bulk action = %d", rec.Code)
	}

	// Реконсиляция: 303 без дрейфа (состояние согласовано).
	rec = e.do("POST", "/clients/reconcile", nil, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("reconcile = %d", rec.Code)
	}
	evs, _ := e.st.ListEvents(0)
	for _, ev := range evs {
		if ev.Type == store.EventPeerOrphan || ev.Type == store.EventPeerMissing {
			t.Errorf("unexpected drift event on clean state: %+v", ev)
		}
	}

	// Delete: конфиг возвращён к исходным байтам.
	rec = e.do("DELETE", "/clients/"+id, nil, sess)
	if rec.Code == http.StatusSeeOther {
		t.Error("DELETE method must not be a mutation route (формы/HTMX используют POST)")
	}
	rec = e.do("POST", "/clients/"+id+"/delete", nil, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete = %d", rec.Code)
	}
	if e.confText(t) != origConf {
		t.Errorf("conf not restored after delete:\n%s", e.confText(t))
	}
	if _, found, _ := e.st.GetClient(id); found {
		t.Error("record still exists")
	}

	// Неизвестный/невалидный id → 404.
	for _, target := range []string{
		"/clients/ffffffffffffffff/delete",
		"/clients/not-a-hex-id/delete",
		"/clients/ffffffffffffffff/conf",
	} {
		method := http.MethodPost
		if strings.HasSuffix(target, "/conf") {
			method = http.MethodGet
		}
		if rec := e.do(method, target, nil, sess); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", method, target, rec.Code)
		}
	}
}

func TestMonitoringFragmentDoesNotConsumeSessionFlash(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	e.createClient(t, sess, url.Values{"name": {"flash-owner"}})

	// A polling request in another tab must not consume the POST's flash.
	if rec := e.do("GET", "/monitoring/fragment", nil, sess); rec.Code != http.StatusOK {
		t.Fatalf("fragment = %d: %s", rec.Code, rec.Body.String())
	}
	page := e.do("GET", "/clients", nil, sess)
	want := i18n.T(i18n.LangRU, "flash.client_created")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), want) {
		t.Fatalf("GET /clients after fragment = %d, missing flash %q", page.Code, want)
	}
	if again := e.do("GET", "/clients", nil, sess); strings.Contains(again.Body.String(), want) {
		t.Fatal("flash was not consumed exactly once by ordinary page")
	}
}

// TestClientExportEndpoints — экспорт §4.3: .conf (официальное имя), ссылка
// vpn://, PNG QR (payload = ТЕКСТ .conf, а не vpn:// — QR-парсеры приложений
// принимают wg-quick INI) и ZIP.
func TestClientExportEndpoints(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})

	// --- .conf ---
	rec := e.do("GET", "/clients/"+id+"/conf", nil, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET conf = %d", rec.Code)
	}
	disp := rec.Header().Get("Content-Disposition")
	if !strings.Contains(disp, `filename="amnezia_for_awg.conf"`) {
		t.Errorf("Content-Disposition = %q", disp)
	}
	confBody := rec.Body.String()
	stored, _, _ := e.st.GetClient(id)
	for _, want := range []string{
		"PrivateKey = " + stored.PrivateKey,        // ключ клиента из store
		"PublicKey = " + awgtest.Key(3),            // серверный публичный ключ
		"PresharedKey = " + awgtest.Key(4),         // серверский PSK
		"HeaderProtectionKey = " + awgtest.Key(12), // HPK сервера
		"Endpoint = vpn.example.test:55424",
		"Address = " + stored.VPNIP + "/32",
	} {
		if !strings.Contains(confBody, want) {
			t.Errorf("conf lacks %q", want)
		}
	}

	// --- vpn:// ---
	rec = e.do("GET", "/clients/"+id+"/vpn", nil, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET vpn = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("vpn content-type = %q", ct)
	}
	link := rec.Body.String()
	if !strings.HasPrefix(link, "vpn://") {
		t.Fatalf("link = %q", link)
	}
	payload, err := awg.DecodeVPNURL(link)
	if err != nil {
		t.Fatalf("decode vpn://: %v", err)
	}
	var top map[string]any
	if err := json.Unmarshal(payload, &top); err != nil {
		t.Fatalf("payload JSON: %v", err)
	}
	if top["format_version"] != float64(1) || top["defaultContainer"] != "amnezia-awg2" {
		t.Errorf("payload metadata = %v", top)
	}
	awgObj := top["containers"].([]any)[0].(map[string]any)["awg"].(map[string]any)
	if awgObj["protocol_version"] != "3.1" {
		t.Errorf("protocol_version = %v", awgObj["protocol_version"])
	}
	if !strings.Contains(awgObj["last_config"].(string), stored.PrivateKey) {
		t.Error("last_config must carry the client conf (with its private key)")
	}

	// --- QR: PNG, и байты ТОЧНО равны кодированию текста .conf ---
	rec = e.do("GET", "/clients/"+id+"/qr", nil, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET qr = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("qr content-type = %q", ct)
	}
	qrBytes := rec.Body.Bytes()
	img, err := png.Decode(bytes.NewReader(qrBytes))
	if err != nil {
		t.Fatalf("png decode: %v", err)
	}
	if b := img.Bounds(); b.Dx() != qrPNGSize || b.Dy() != qrPNGSize {
		t.Errorf("qr size = %dx%d, want %d", b.Dx(), b.Dy(), qrPNGSize)
	}
	// Детерминированный кодировщик: равенство PNG ⇒ закодирован ровно этот .conf.
	wantQR, err := qrcode.Encode(confBody, qrcode.Medium, qrPNGSize)
	if err != nil {
		t.Fatalf("qrcode.Encode: %v", err)
	}
	if !bytes.Equal(qrBytes, wantQR) {
		t.Error("QR payload differs from the client .conf text")
	}

	// Ёмкость типичного payload: библиотека не содержит декодера (только
	// генерация), поэтому проверка структурная: Content идентичен конфигу, а
	// версия QR укладывается в максимальную (40) для ECC Medium.
	q, err := qrcode.New(confBody, qrcode.Medium)
	if err != nil {
		t.Fatalf("qrcode.New: %v", err)
	}
	if q.Content != confBody {
		t.Error("qrcode content mismatch")
	}
	if q.VersionNumber < 1 || q.VersionNumber > 40 {
		t.Errorf("qr version = %d, want 1..40", q.VersionNumber)
	}
	t.Logf("QR capacity: conf=%d bytes → QR version %d (ECC Medium, max byte capacity 2331 at v40)",
		len(confBody), q.VersionNumber)

	// --- ZIP ---
	rec = e.do("GET", "/clients/zip", nil, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET zip = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("zip content-type = %q", ct)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("PK\x03\x04")) {
		t.Error("zip magic missing")
	}
}

// TestClientExportWithoutEndpoint — без SERVER_ENDPOINT экспорт невозможен:
// 409 с переводом, а не пустой конфиг.
func TestClientExportWithoutEndpoint(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"bob"}})

	want := i18n.T(i18n.LangRU, "err.endpoint_unset")
	for _, target := range []string{
		"/clients/" + id + "/conf",
		"/clients/" + id + "/vpn",
		"/clients/" + id + "/qr",
		"/clients/zip",
	} {
		rec := e.do("GET", target, nil, sess)
		if rec.Code != http.StatusConflict {
			t.Errorf("GET %s = %d, want 409", target, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), html.EscapeString(want)) {
			t.Errorf("GET %s lacks %q", target, want)
		}
	}
}

// TestSubnetErrorsAreDistinguishable — ТЗ §13 (понятная диагностика): «подсеть
// не задана» и «подсеть исчерпана» — РАЗНЫЕ переводимые сообщения под формой,
// а не общий flash.error; детали конфига (raw Address) в ответ не попадают.
func TestSubnetErrorsAreDistinguishable(t *testing.T) {
	replaceAddress := func(e *env, from, to string) {
		e.t.Helper()
		path := filepath.Join(e.dataRoot, "awg0.conf")
		raw, err := os.ReadFile(path)
		if err != nil {
			e.t.Fatalf("read conf: %v", err)
		}
		if !strings.Contains(string(raw), from) {
			e.t.Fatalf("conf lacks %q", from)
		}
		if err := os.WriteFile(path,
			[]byte(strings.Replace(string(raw), from, to, 1)), 0o600); err != nil {
			e.t.Fatalf("write conf: %v", err)
		}
	}
	generic := i18n.T(i18n.LangRU, "flash.error")

	cases := []struct {
		name string
		mut  func(e *env)
		want string
	}{
		{"no subnet", func(e *env) { replaceAddress(e, "Address = 10.8.1.0/24\n", "") },
			i18n.T(i18n.LangRU, "err.no_subnet")},
		{"subnet exhausted", func(e *env) { replaceAddress(e, "Address = 10.8.1.0/24", "Address = 10.8.1.0/31") },
			i18n.T(i18n.LangRU, "err.subnet_exhausted")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			sess := e.completeSetup(testUser, testPass)
			tc.mut(e)

			rec := e.do("POST", "/clients", url.Values{"name": {"n"}}, sess)
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /clients = %d, want 200; body: %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if !strings.Contains(body, tc.want) {
				t.Errorf("body lacks distinct message %q", tc.want)
			}
			if strings.Contains(body, generic) {
				t.Errorf("diagnostic collapsed into generic %q", generic)
			}
			// Сырые значения конфига в ответ не утекают (ТЗ §13).
			if strings.Contains(body, "10.8.1.0/31") || strings.Contains(body, "Address = ") {
				t.Errorf("response leaks raw config values")
			}
		})
	}
}

// TestMetadataErrorRendersUnderItsFormWithEcho — контракт §5/§11 + ТЗ §9.3:
// ошибки POST /clients/{id}/metadata рендерятся под ФОРМОЙ-ИСТОЧНИКОМ (строки
// клиента), введённые значения сохраняются, форма создания ошибок не получает;
// неизвестный id → 404.
func TestMetadataErrorRendersUnderItsFormWithEcho(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}, "notes": {"home"}})
	// Вторая строка: состояние ошибки не должно расползтись на чужие строки.
	other, _ := e.createClient(t, sess, url.Values{"name": {"bob"}})

	tooLong := strings.Repeat("н", 1001)
	rec := e.do("POST", "/clients/"+id+"/metadata",
		url.Values{"name": {"typed-name"}, "notes": {tooLong}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("metadata with invalid notes = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	metaForm := `action="/clients/` + id + `/metadata"`
	iMeta := strings.Index(body, metaForm)
	if iMeta < 0 {
		t.Fatalf("metadata form of the target row missing")
	}

	// Ошибка привязана к своей форме: спан с id ЭТОЙ формы идёт после её открытия.
	metaErr := `id="err-meta-` + id + `-notes"`
	iErr := strings.Index(body, metaErr)
	if iErr < 0 {
		t.Errorf("metadata error span %q missing", metaErr)
	} else if iErr < iMeta {
		t.Errorf("metadata error renders before its form (iErr=%d iMeta=%d)", iErr, iMeta)
	}
	if want := i18n.T(i18n.LangRU, "err.form"); !strings.Contains(body[iMeta:], want) {
		t.Errorf("metadata form lacks translated error %q", want)
	}
	// Форма создания ошибок из этой формы не получает.
	for _, foreign := range []string{`id="err-client-name"`, `id="err-client-notes"`} {
		if strings.Contains(body, foreign) {
			t.Errorf("metadata error rendered under the create form: %s", foreign)
		}
	}
	// Echo: введённые значения сохранены в своей форме и только в ней.
	iName := strings.Index(body, `value="typed-name"`)
	if iName < iMeta {
		t.Errorf("typed name not echoed under its form (index=%d)", iName)
	}
	if n := strings.Count(body, `value="typed-name"`); n != 1 {
		t.Errorf("typed name echoed %d times, want exactly 1 (своя строка)", n)
	}
	if !strings.Contains(body[iMeta:], tooLong) {
		t.Errorf("typed notes not echoed under their form")
	}
	// Чужая строка (bob) не получает ни ошибок, ни echo.
	if strings.Contains(body, `id="err-meta-`+other+`-`) {
		t.Errorf("error state leaked into another row (%s)", other)
	}
	// Ошибка presence-валидации — там же, под своим полем.
	rec = e.do("POST", "/clients/"+id+"/metadata",
		url.Values{"name": {"   "}, "notes": {"keep-me"}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("blank name = %d, want 200", rec.Code)
	}
	body = rec.Body.String()
	iMeta = strings.Index(body, metaForm)
	iErr = strings.Index(body, `id="err-meta-`+id+`-name"`)
	if iErr < iMeta {
		t.Errorf("required error not rendered under the metadata form (iErr=%d iMeta=%d)", iErr, iMeta)
	}
	if !strings.Contains(body[iMeta:], i18n.T(i18n.LangRU, "err.required")) {
		t.Errorf("metadata form lacks err.required")
	}
	if !strings.Contains(body[iMeta:], "keep-me") {
		t.Errorf("notes input lost on error")
	}
	// Store не изменился: echo ≠ сохранение.
	stored, found, err := e.st.GetClient(id)
	if err != nil || !found {
		t.Fatalf("GetClient: found=%v err=%v", found, err)
	}
	if stored.Name != "alice" || stored.Notes != "home" {
		t.Errorf("record changed by a rejected update: %+v", stored)
	}

	// Неизвестный id: форма-источник не существует → 404 (контракт §11.2).
	rec = e.do("POST", "/clients/ffffffffffffffff/metadata",
		url.Values{"name": {"   "}}, sess)
	if rec.Code != http.StatusNotFound {
		t.Errorf("metadata error for unknown id = %d, want 404", rec.Code)
	}
}

// TestCreateOperationalFailureRendersFormErrorWithEcho — инъекция сбоя
// применения через шов Runner (`awg syncconf` недоступен, awg0 не поднят):
// контракт §11.2 требует 200 с переведённой _form-ошибкой (класс известных
// операционных), введённые значения формы сохраняются, клиент НЕ создаётся,
// откат A7 не нарушен; сырые детали сбоя в ответ не попадают (ТЗ §13).
func TestCreateOperationalFailureRendersFormErrorWithEcho(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t)
	e.fakeAWG.Fail[e.syncConfFailKey()] = errors.New("awg0 is down")

	rec := e.do("POST", "/clients",
		url.Values{"name": {"typed-name"}, "notes": {"typed-notes"}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /clients with failed syncconf = %d, want 200 (_form); body: %s",
			rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if want := i18n.T(i18n.LangRU, "err.apply_failed"); !strings.Contains(body, want) {
		t.Errorf("body lacks translated _form message %q", want)
	}
	if strings.Contains(body, "awg0 is down") {
		t.Error("raw runner error leaked into the response")
	}
	if !strings.Contains(body, `value="typed-name"`) || !strings.Contains(body, "typed-notes") {
		t.Error("entered create-form values lost on operational error")
	}
	clients, err := e.st.ListClients()
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 0 {
		t.Errorf("store has %d clients, want 0 (запись не создана)", len(clients))
	}
	if e.confText(t) != confBefore {
		t.Errorf("conf changed despite failed syncconf (откат A7 нарушен):\n%s", e.confText(t))
	}
	// Неизвестная причина: общее сообщение сохраняется, ложный класс причины
	// не утверждается; legacy-событие (detail без маркера) рендерится как раньше.
	if strings.Contains(body, "Не удалось применить конфигурацию: интерфейс awg0 недоступен") {
		t.Error("unknown cause must not claim interface-unavailable")
	}
	legacy := store.Event{Type: store.EventConfigApplyFailed, Detail: "create"}
	if got, want := eventMessage(i18n.LangRU, legacy), i18n.T(i18n.LangRU, "event.config_apply_failed", "create"); got != want {
		t.Errorf("legacy journal rendering changed: %q", got)
	}
}

// TestRowMutationOperationalFailureRendersFormError — строковая мутация
// (disable): сбой применения → 200 с _form вместо 500, состояние конфига и
// записи не тронуто.
func TestRowMutationOperationalFailureRendersFormError(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})
	confBefore := e.confText(t)
	e.fakeAWG.Fail[e.syncConfFailKey()] = errors.New("awg0 is down")

	rec := e.do("POST", "/clients/"+id+"/disable", nil, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable with failed syncconf = %d, want 200 (_form); body: %s",
			rec.Code, rec.Body.String())
	}
	if want := i18n.T(i18n.LangRU, "err.apply_failed"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("body lacks translated _form message %q", want)
	}
	client, found, err := e.st.GetClient(id)
	if err != nil || !found || !client.Enabled {
		t.Errorf("record changed despite failed apply: %+v found=%v err=%v", client, found, err)
	}
	if e.confText(t) != confBefore {
		t.Errorf("conf changed despite failed syncconf:\n%s", e.confText(t))
	}
}

// TestCreateIfaceUnavailableNamesCauseClass — распознанный класс причины
// «интерфейс недоступен» (сигнатура wg(8)): форма создания НАЗЫВАЕТ причину и
// атомарный исход (RU/EN, без общего «применение не удалось»), клиент не
// создан, конфиг байт-в-байт, журнал несёт маркер op|interface_unavailable и
// рендерится причиной в обоих языках; сырой stderr — только в лог (ТЗ §13).
func TestCreateIfaceUnavailableNamesCauseClass(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	confBefore := e.confText(t)
	e.fakeAWG.Fail[e.syncConfFailKey()] = errors.New("Unable to retrieve current interface configuration")
	for lang, want := range map[string]string{
		i18n.LangRU: "Не удалось применить конфигурацию: интерфейс awg0 недоступен. Клиент не создан.",
		i18n.LangEN: "Failed to apply configuration: interface awg0 is unavailable. The client was not created.",
	} {
		body := e.do("POST", "/clients", url.Values{"name": {"typed"}}, sess, &http.Cookie{Name: CookieLang, Value: lang}).Body.String()
		if generic, raw := i18n.T(lang, "err.apply_failed"), "Unable to retrieve current interface configuration"; strings.Contains(body, generic) || strings.Contains(body, raw) {
			t.Errorf("%s: body leaks generic fallback or raw wg stderr", lang)
		}
		if !strings.Contains(body, want) {
			t.Errorf("%s: body lacks causal message %q", lang, want)
		}
		if evs := e.events(t, store.EventConfigApplyFailed); len(evs) == 0 {
			t.Fatal("config_apply_failed event missing")
		} else if op, cause := clients.SplitApplyDetail(evs[0].Detail); op != "create" || cause != clients.CauseInterfaceUnavailable {
			t.Errorf("%s: journal detail = %q, want create|%s", lang, evs[0].Detail, clients.CauseInterfaceUnavailable)
		} else if got, w := eventMessage(lang, evs[0]), i18n.T(lang, "event.config_apply_failed_interface_unavailable", "create"); got != w {
			t.Errorf("%s: journal = %q, want %q", lang, got, w)
		}
	}
	if rows, err := e.st.ListClients(); err != nil || len(rows) != 0 || e.confText(t) != confBefore {
		t.Errorf("rollback broken: rows=%v err=%v conf-unchanged=%v", rows, err, e.confText(t) == confBefore)
	}
}

// TestRowMutationIfaceUnavailableNamesCauseClass — та же причина на строковой
// мутации (disable): вариант «Изменения не применены» (не «Клиент не создан»),
// журнал несёт disable|interface_unavailable, состояние строки и конфига не
// тронуто.
func TestRowMutationIfaceUnavailableNamesCauseClass(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})
	confBefore := e.confText(t)
	e.fakeAWG.Fail[e.syncConfFailKey()] = errors.New("Unable to retrieve current interface configuration")
	body := e.do("POST", "/clients/"+id+"/disable", nil, sess).Body.String()
	if want := "Не удалось применить конфигурацию: интерфейс awg0 недоступен. Изменения не применены."; !strings.Contains(body, want) {
		t.Errorf("body lacks causal mutation message %q", want)
	}
	if strings.Contains(body, "Клиент не создан") {
		t.Error("row mutation must not claim «Клиент не создан»")
	}
	if client, found, err := e.st.GetClient(id); err != nil || !found || !client.Enabled || e.confText(t) != confBefore {
		t.Errorf("state changed despite failed apply: found=%v err=%v conf-unchanged=%v", found, err, e.confText(t) == confBefore)
	}
	if evs := e.events(t, store.EventConfigApplyFailed); len(evs) != 1 {
		t.Errorf("config_apply_failed events = %d, want 1", len(evs))
	} else if op, cause := clients.SplitApplyDetail(evs[0].Detail); op != "disable" || cause != clients.CauseInterfaceUnavailable {
		t.Errorf("journal detail = %q, want disable|%s", evs[0].Detail, clients.CauseInterfaceUnavailable)
	}
}

// TestBulkIfaceUnavailableNamesCauseClass — причинное сообщение массовых
// операций (решение пользователя): когда ВСЕ сбои bulk несут распознанный класс
// «интерфейс недоступен», flash называет причину и исход и сохраняет счётчики
// (RU/EN); частичный успех НЕ утверждает «Изменения не применены» (ключ
// _partial); смешанные/нераспознанные причины остаются прежними счётчиками без
// имени причины (ложный класс не утверждается).
func TestBulkIfaceUnavailableNamesCauseClass(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)
	alice, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})
	bob, _ := e.createClient(t, sess, url.Values{"name": {"bob"}})
	e.fakeAWG.Fail[e.syncConfFailKey()] = errors.New("Unable to retrieve current interface configuration")

	for _, tc := range []struct {
		name, lang, action, want, refuse string
		ids                              []string
	}{
		{name: "uniform interface-unavailable RU", lang: i18n.LangRU, action: "disable", ids: []string{alice, bob},
			want: "Не удалось применить конфигурацию: интерфейс awg0 недоступен. Изменения не применены. Массовая операция: выполнено 0 из 2."},
		{name: "uniform interface-unavailable EN", lang: i18n.LangEN, action: "disable", ids: []string{alice, bob},
			want: "Failed to apply configuration: interface awg0 is unavailable. The changes were not applied. Bulk operation: 0 of 2 done."},
		{name: "mixed causes use per-client details", lang: i18n.LangRU, action: "delete", ids: []string{alice, "ffffffffffffffff"},
			want: "Массовая операция: выполнено 0 из 2.", refuse: "интерфейс awg0 недоступен. Изменения не применены. Массовая операция"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lang := &http.Cookie{Name: CookieLang, Value: tc.lang}
			rec := e.do("POST", "/clients/bulk", url.Values{"action": {tc.action}, "id": tc.ids}, sess, lang)
			if rec.Code != http.StatusSeeOther {
				t.Fatalf("bulk = %d", rec.Code)
			}
			page := e.do("GET", "/clients", nil, append(rec.Result().Cookies(), lang)...)
			body := page.Body.String()
			if !strings.Contains(body, tc.want) {
				t.Errorf("flash lacks %q", tc.want)
			}
			if tc.refuse == "" {
				// Единая причина названа один раз в базовом сообщении; клиенты
				// перечислены по именам без повторения предложения причины.
				cause := "интерфейс awg0 недоступен"
				if tc.lang == i18n.LangEN {
					cause = "interface awg0 is unavailable"
				}
				if n := strings.Count(body, cause); n != 1 {
					t.Errorf("uniform-cause flash repeats cause %d times, want 1", n)
				}
				for _, named := range []string{"alice (" + alice + ")", "bob (" + bob + ")"} {
					if !strings.Contains(body, named) {
						t.Errorf("uniform-cause flash lacks failed client %q", named)
					}
				}
			}
			if tc.action == "delete" {
				for _, detail := range []string{"alice (" + alice + "):", "интерфейс awg0 недоступен", "ffffffffffffffff:", "Клиент больше не существует."} {
					if !strings.Contains(body, detail) {
						t.Errorf("mixed bulk result lacks %q", detail)
					}
				}
			}
			if tc.refuse != "" && strings.Contains(body, tc.refuse) {
				t.Errorf("flash must not claim %q", tc.refuse)
			}
		})
	}

	// Политика ключа flash: частичный успех и смешанные причины (синтетический
	// BulkResult — HTTP-частичность с однородной причиной FakeRunner-швом не
	// воспроизводима: сбои команды детерминированы ключом).
	iface := errors.Join(clients.ErrInterfaceUnavailable, errors.New("wg syncconf failed"))
	partial := clients.BulkResult{Requested: 3, Succeeded: []string{"a"},
		Failed: []string{"b", "c"}, FailedErrs: []error{iface, iface}}
	if key := bulkFlashKey(partial); key != "flash.clients_bulk_interface_unavailable_partial" {
		t.Errorf("partial key = %q", key)
	}
	if msg := i18n.T(i18n.LangRU, bulkFlashKey(partial), 1, 3); !strings.Contains(msg, "интерфейс awg0 недоступен") ||
		strings.Contains(msg, "Изменения не применены") || !strings.Contains(msg, "выполнено 1 из 3") {
		t.Errorf("partial flash = %q", msg)
	}
	mixed := clients.BulkResult{Requested: 2, Failed: []string{"b", "c"},
		FailedErrs: []error{iface, errors.New("boom")}}
	if key := bulkFlashKey(mixed); key != "flash.clients_bulk" {
		t.Errorf("mixed/unrecognized key = %q", key)
	}
}

// TestCorruptConfRendersFormError — классифицированный битый awg0.conf
// (awg.ErrConfFormat, environment-класс пакета 6.1d): 200 с _form =
// err.conf_format вместо прежнего 500; «применение не удалось» не показывается
// (причина точнее). Оракул обновлён осознанно: битый формат теперь известный
// класс, а не «неожиданный».
func TestCorruptConfRendersFormError(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)
	if err := os.WriteFile(filepath.Join(e.dataRoot, "awg0.conf"),
		[]byte("[Peer]\nPublicKey = x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := e.do("POST", "/clients", url.Values{"name": {"n"}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /clients with broken conf = %d, want 200 (_form); body: %s",
			rec.Code, rec.Body.String())
	}
	if want := i18n.T(i18n.LangRU, "err.conf_format"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("body lacks translated _form message %q", want)
	}
	if strings.Contains(rec.Body.String(), i18n.T(i18n.LangRU, "err.apply_failed")) {
		t.Error("classified corrupt conf must not be reported as generic apply failure")
	}
}

// TestUnexpectedMutationErrorStays500 — класс «неожиданные ошибки»: truly
// нетипизированный отказ (awg0.conf не читается как файл — каталог вместо
// файла, ни один класс 6.1d не срабатывает) остаётся 500 и не превращается в
// ошибку формы.
func TestUnexpectedMutationErrorStays500(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)
	confPath := filepath.Join(e.dataRoot, "awg0.conf")
	if err := os.Remove(confPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(confPath, 0o600); err != nil {
		t.Fatal(err)
	}
	rec := e.do("POST", "/clients", url.Values{"name": {"n"}}, sess)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("POST /clients with untyped read failure = %d, want 500; body: %s",
			rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), i18n.T(i18n.LangRU, "err.apply_failed")) ||
		strings.Contains(rec.Body.String(), i18n.T(i18n.LangRU, "err.conf_format")) {
		t.Error("unexpected error must not be presented as a form error")
	}
}

// TestKeygenFailureRendersFormError — environment-класс сбоя генерации ключей
// (`awg genkey` падает в runtime-шве, awg.ErrKeygen): 200 с _form = err.keygen,
// не 500 и не err.apply_failed; причина (stderr команды) в ответ не уходит (§13).
func TestKeygenFailureRendersFormError(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)
	e.fakeAWG.Fail[awgtest.KeyOf("awg", "genkey")] = errors.New("genkey: simulated failure")

	rec := e.do("POST", "/clients", url.Values{"name": {"n"}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /clients with failed genkey = %d, want 200 (_form); body: %s",
			rec.Code, rec.Body.String())
	}
	if want := i18n.T(i18n.LangRU, "err.keygen"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("body lacks translated _form message %q", want)
	}
	if strings.Contains(rec.Body.String(), "simulated failure") {
		t.Error("failure details leaked into the response (§13)")
	}
}

// TestServerKeysMissingRendersFormError — отсутствие серверного PSK при
// операциях, которым он нужен: создание клиента → 200 с _form =
// err.server_keys_missing (явный отказ, без имени файла), экспорт ZIP → 409 с
// тем же сообщением; ни одна операция не отвечает 500.
func TestServerKeysMissingRendersFormError(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	if err := os.Remove(filepath.Join(e.dataRoot, "wireguard_psk.key")); err != nil {
		t.Fatal(err)
	}

	rec := e.do("POST", "/clients", url.Values{"name": {"n"}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /clients without psk = %d, want 200 (_form); body: %s",
			rec.Code, rec.Body.String())
	}
	if want := i18n.T(i18n.LangRU, "err.server_keys_missing"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("body lacks translated _form message %q", want)
	}
	if strings.Contains(rec.Body.String(), "wireguard_psk.key") {
		t.Error("key file path leaked into the response (§13)")
	}

	zip := e.do("GET", "/clients/zip", nil, sess)
	if zip.Code != http.StatusConflict {
		t.Fatalf("GET /clients/zip without psk = %d, want 409; body: %s",
			zip.Code, zip.Body.String())
	}
	if want := i18n.T(i18n.LangRU, "err.server_keys_missing"); !strings.Contains(zip.Body.String(), want) {
		t.Errorf("409 body lacks translated message %q", want)
	}
}

// TestRowMutationNoConfigKeepsFlashRedirect — сохранённая строка контракта
// §11.2: err.no_config при строковой мутации → flash + 303 (специальный класс
// строки, НЕ _form и НЕ 500); сообщение показывается после перехода.
func TestRowMutationNoConfigKeepsFlashRedirect(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})
	if err := os.Remove(filepath.Join(e.dataRoot, "awg0.conf")); err != nil {
		t.Fatal(err)
	}

	rec := e.do("POST", "/clients/"+id+"/disable", nil, sess)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("disable without conf = %d, want 303 flash; body: %s",
			rec.Code, rec.Body.String())
	}
	// Deterministic one-shot signal for JS context restore (C02): the
	// ErrNoConfig redirect carries ?manage=<id>. Without JS the parameter
	// is inert and the flash still renders (followed below).
	if loc := rec.Header().Get("Location"); loc != "/clients?manage="+id {
		t.Fatalf("disable without conf Location = %q, want %q", loc, "/clients?manage="+id)
	}
	page := e.do("GET", rec.Header().Get("Location"), nil, rec.Result().Cookies()...)
	if want := i18n.T(i18n.LangRU, "err.no_config"); !strings.Contains(page.Body.String(), want) {
		t.Errorf("flash %q not shown after redirect (status %d)", want, page.Code)
	}

	// Inventory pin: delete submits no mutation context, so its ErrNoConfig
	// redirect carries no manage signal (a deleted row is never signalled).
	del := e.do("POST", "/clients/"+id+"/delete", nil, sess)
	if del.Code != http.StatusSeeOther {
		t.Fatalf("delete without conf = %d, want 303 flash; body: %s",
			del.Code, del.Body.String())
	}
	if loc := del.Header().Get("Location"); loc != "/clients" {
		t.Fatalf("delete without conf Location = %q, want %q", loc, "/clients")
	}
}

// failUpdateStore — store.Store, у которого падает только UpdateClient:
// инъекция сбоя commit store метаданных при живом чтении страницы.
type failUpdateStore struct {
	store.Store
	err error
}

func (s failUpdateStore) UpdateClient(id string, mut func(*store.Client) error,
	now time.Time, events ...store.Event,
) error {
	return s.err
}

// TestMetadataCommitFailureRendersFormErrorWithEcho — сбой commit store
// (известный операционный класс) → 200: ошибка _form рендерится под формой
// метаданных строки-источника, введённые значения сохранены, запись не
// изменена, сырая ошибка store не утекает.
func TestMetadataCommitFailureRendersFormErrorWithEcho(t *testing.T) {
	e := newEnvWithStore(t, func(inner store.Store) store.Store {
		return failUpdateStore{Store: inner, err: errors.New("bbolt: disk full")}
	})
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}, "notes": {"home"}})

	rec := e.do("POST", "/clients/"+id+"/metadata",
		url.Values{"name": {"typed-name"}, "notes": {"typed-notes"}}, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("metadata commit failure = %d, want 200 (_form); body: %s",
			rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	metaForm := `action="/clients/` + id + `/metadata"`
	iForm, iMsg := strings.Index(body, metaForm),
		strings.Index(body, i18n.T(i18n.LangRU, "err.apply_failed"))
	if iForm < 0 || iMsg < 0 {
		t.Fatalf("metadata form index=%d, _form message index=%d", iForm, iMsg)
	}
	if iMsg < iForm {
		t.Error("_form error must render inside its source form (после открытия)")
	}
	if !strings.Contains(body, `value="typed-name"`) || !strings.Contains(body, "typed-notes") {
		t.Error("entered metadata values lost on operational error")
	}
	if strings.Contains(body, "bbolt: disk full") {
		t.Error("raw store error leaked into the response")
	}
	stored, found, err := e.st.GetClient(id)
	if err != nil || !found || stored.Name != "alice" || stored.Notes != "home" {
		t.Errorf("record changed despite failed commit: %+v found=%v err=%v", stored, found, err)
	}
}

// TestNoSecretsInClientFlowLogs — приватные ключи, PSK, HeaderProtectionKey,
// содержимое .conf и vpn://-ссылка не попадают в логи (ТЗ §13).
func TestNoSecretsInClientFlowLogs(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})
	stored, found, err := e.st.GetClient(id)
	if err != nil || !found {
		t.Fatalf("GetClient: found=%v err=%v", found, err)
	}
	e.do("POST", "/clients/"+id+"/metadata", url.Values{"name": {"alice"}, "notes": {"n"}}, sess)
	e.do("POST", "/clients/"+id+"/disable", nil, sess)
	e.do("POST", "/clients/"+id+"/enable", nil, sess)
	confRec := e.do("GET", "/clients/"+id+"/conf", nil, sess)
	vpnRec := e.do("GET", "/clients/"+id+"/vpn", nil, sess)
	e.do("GET", "/clients/"+id+"/qr", nil, sess)
	e.do("GET", "/clients/zip", nil, sess)
	e.do("POST", "/clients/reconcile", nil, sess)
	e.do("POST", "/clients/"+id+"/delete", nil, sess)

	secrets := []string{
		stored.PrivateKey,     // приватный ключ клиента
		awgtest.Key(11),       // серверный приватный ключ (из awg0.conf)
		awgtest.Key(12),       // HeaderProtectionKey
		awgtest.Key(3),        // серверный публичный ключ — не секрет, но в логи не нужен
		awgtest.Key(4),        // PSK
		vpnRec.Body.String(),  // полная vpn://-ссылка (содержит ключи)
		confRec.Body.String(), // полный .conf
		"PrivateKey =",
		"vpn://",
	}
	logs := e.logs.String()
	for _, s := range secrets {
		if s == "" {
			continue
		}
		if strings.Contains(logs, s) {
			t.Errorf("secret %q leaked into logs", s)
		}
	}
}

// TestClientExportNoStoreHeaders — SEC-3: ВСЕ экспорты с приватными ключами
// (.conf, vpn://, PNG QR, ZIP) отдаются с запретом кэширования (ТЗ §11/§13:
// ни браузерный кэш, ни прокси не должны хранить ключи).
func TestClientExportNoStoreHeaders(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})

	for _, target := range []string{
		"/clients/" + id + "/conf",
		"/clients/" + id + "/vpn",
		"/clients/" + id + "/qr",
		"/clients/zip",
	} {
		rec := e.do("GET", target, nil, sess)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", target, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", target, cc)
		}
		if pr := rec.Header().Get("Pragma"); pr != "no-cache" {
			t.Errorf("GET %s Pragma = %q, want no-cache", target, pr)
		}
	}
}

// TestClientMutationContextRoundTrip: create/delete/bulk return the roster
// context (search/filter/sort) in the redirect, and the returning GET renders
// the controls with those values; a validation error keeps the same context.
// Values are whitelisted, so a hostile request cannot smuggle URL state.
func TestClientMutationContextRoundTrip(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	alice, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})
	bob, _ := e.createClient(t, sess, url.Values{"name": {"bob"}})

	withContext := func(v url.Values) url.Values {
		v.Set("q", "ali")
		v.Set("f", "enabled")
		v.Set("s", "name-asc")
		return v
	}
	const wantLoc = "/clients?f=enabled&q=ali&s=name-asc"
	assertContext := func(t *testing.T, body string) {
		t.Helper()
		for _, marker := range []string{
			`id="clients-search" value="ali"`,
			`<option value="enabled" selected>`,
			`<option value="name-asc" selected>`,
		} {
			if !strings.Contains(body, marker) {
				t.Errorf("returning page missing %q", marker)
			}
		}
	}
	returnTo := func(t *testing.T, rec *httptest.ResponseRecorder) string {
		t.Helper()
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("mutation = %d, want 303; body: %s", rec.Code, rec.Body.String())
		}
		if loc := rec.Header().Get("Location"); loc != wantLoc {
			t.Fatalf("Location = %q, want %q", loc, wantLoc)
		}
		page := e.do("GET", rec.Header().Get("Location"), nil, sess)
		if page.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", wantLoc, page.Code)
		}
		return page.Body.String()
	}

	t.Run("create", func(t *testing.T) {
		assertContext(t, returnTo(t, e.do("POST", "/clients", withContext(url.Values{"name": {"carol"}}), sess)))
	})
	t.Run("delete", func(t *testing.T) {
		body := returnTo(t, e.do("POST", "/clients/"+bob+"/delete", withContext(url.Values{}), sess))
		assertContext(t, body)
		if strings.Contains(body, `/clients/`+bob+`/metadata`) {
			t.Error("returned list reopens the deleted target")
		}
	})
	t.Run("bulk", func(t *testing.T) {
		assertContext(t, returnTo(t, e.do("POST", "/clients/bulk", withContext(url.Values{"action": {"disable"}, "id": {alice}}), sess)))
	})
	t.Run("error", func(t *testing.T) {
		rec := e.do("POST", "/clients", withContext(url.Values{"name": {"   "}}), sess)
		if rec.Code != http.StatusOK {
			t.Fatalf("invalid create = %d, want 200", rec.Code)
		}
		assertContext(t, rec.Body.String())
	})
	t.Run("whitelist", func(t *testing.T) {
		rec := e.do("POST", "/clients", url.Values{"name": {"dave"}, "q": {"x"}, "f": {"<script>"}, "s": {"bogus"}}, sess)
		if loc := rec.Header().Get("Location"); loc != "/clients?q=x" {
			t.Errorf("unvalidated context leaked into redirect: %q", loc)
		}
	})
}
