package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"amnezia-ui/internal/auth"
	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/config"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/server"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/tc"
	"amnezia-ui/internal/traffic"
	"amnezia-ui/internal/web"
)

// syncBuffer — буфер логов, безопасный для параллельных горутин теста.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

const (
	testUser = "admin01"
	testPass = "CorrectHorseBattery9"
)

type env struct {
	t         *testing.T
	app       *App
	handler   http.Handler
	st        store.Store
	logs      *syncBuffer
	tokenPath string
	cfg       config.Config
	// clients-окружение (Этап 3): фейковый awg-исполнитель и каталог состояния
	// (awg0.conf + ключи сервера) — тесты мутаций/экспорта работают без живого awg.
	svc      *clients.Service
	srv      *server.Service
	traffic  *traffic.Service
	fakeAWG  *awgtest.FakeRunner
	dataRoot string
	probe    *awg.Status
	// defaultsPath — тестовый baked-файл дефолтов первичной инициализации
	// (зеркало deploy/awg-defaults.env), передаётся в server.Options.
	defaultsPath string
}

func newEnv(t *testing.T, extra ...map[string]string) *env {
	t.Helper()
	return newEnvWithStore(t, nil, extra...)
}

// newEnvWithStore — newEnv с опциональной обёрткой store: единственный способ
// смоделировать сбой ОДНОЙ операции записи (например, UpdateClient), не ломая
// чтение страницы, которое идёт тем же store.
func newEnvWithStore(t *testing.T, wrap func(store.Store) store.Store, extra ...map[string]string) *env {
	return newEnvWithRunner(t, wrap, nil, extra...)
}

func newEnvWithRunner(t *testing.T, wrap func(store.Store) store.Store, runnerWrap func(awg.Runner) awg.Runner, extra ...map[string]string) *env {
	t.Helper()
	dir := t.TempDir()
	m := map[string]string{"DATA_DIR": filepath.Join(dir, "panel")}
	if len(extra) == 1 {
		for k, v := range extra[0] {
			m[k] = v
		}
	}
	cfg, err := config.LoadFrom(func(k string) string { return m[k] })
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	bolt, err := store.Open(filepath.Join(cfg.DataDir, store.DBFileName))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { bolt.Close() })
	var st store.Store = bolt
	if wrap != nil {
		st = wrap(st)
	}

	tokenPath := filepath.Join(dir, "bootstrap.token")
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	if err := EnsureBootstrapToken(st, tokenPath, log); err != nil {
		t.Fatalf("EnsureBootstrapToken: %v", err)
	}
	site, err := web.New()
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}

	dataRoot := filepath.Join(dir, "awgroot")
	if err := awgtest.SeedServerFiles(dataRoot); err != nil {
		t.Fatalf("SeedServerFiles: %v", err)
	}
	fake := awgtest.New()
	var runner awg.Runner = fake
	if runnerWrap != nil {
		runner = runnerWrap(fake)
	}
	runtime := &awg.Runtime{
		Runner:   runner,
		Iface:    awg.DefaultInterface,
		ConfPath: filepath.Join(dataRoot, "awg0.conf"),
		DataRoot: dataRoot,
	}
	// Общий мьютекс конфига — как в cmd/panel/main.go.
	confLock := &sync.Mutex{}
	svc, err := clients.New(clients.Options{
		Store:    st,
		Runtime:  runtime,
		Endpoint: cfg.ServerEndpoint,
		Logger:   log,
		ConfLock: confLock,
	})
	if err != nil {
		t.Fatalf("clients.New: %v", err)
	}
	// Домен учёта/ограничений (Этап 5): боевой сервис на фейках awg/tc.
	tcManager := tc.New(tc.Options{Runner: fake, Iface: awg.DefaultInterface})
	probe := &awg.Status{Known: true, Present: true}
	trafficSvc, err := traffic.New(traffic.Options{
		Store:   st,
		Runtime: runtime,
		TC:      tcManager,
		Clients: svc,
		Logger:  log,
		ProbeInterface: func(context.Context, string, *slog.Logger) awg.Status {
			return *probe
		},
	})
	if err != nil {
		t.Fatalf("traffic.New: %v", err)
	}
	defaultsPath := filepath.Join(dir, "awg-defaults.env")
	if err := os.WriteFile(defaultsPath, []byte(serverDefaultsEnv()), 0o600); err != nil {
		t.Fatalf("write defaults: %v", err)
	}
	srv, err := server.New(server.Options{
		Store:           st,
		Runtime:         runtime,
		Logger:          log,
		EndpointDefault: cfg.ServerEndpoint,
		ConfLock:        confLock,
		AfterRestart:    trafficSvc.RestoreAfterRestart,
		DefaultsPath:    defaultsPath,
	})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}

	app, err := New(Options{
		Store:     st,
		Site:      site,
		Cfg:       cfg,
		Logger:    log,
		TokenPath: tokenPath,
		StartedAt: time.Now().Add(-90 * time.Minute),
		Clients:   svc,
		Server:    srv,
		Traffic:   trafficSvc,
		// Backup/restore (пакет 6.1c): каталог состояния и применение конфига.
		AwgDir:   dataRoot,
		Runtime:  runtime,
		ConfLock: confLock,
	})
	if err != nil {
		t.Fatalf("panel.New: %v", err)
	}
	return &env{
		t: t, app: app, handler: app.Handler(), st: st,
		logs: logs, tokenPath: tokenPath, cfg: cfg,
		svc: svc, srv: srv, traffic: trafficSvc,
		fakeAWG: fake, dataRoot: dataRoot, probe: probe,
		defaultsPath: defaultsPath,
	}
}

func (e *env) do(method, target string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *env) token() string {
	e.t.Helper()
	tok, err := ReadTokenFile(e.tokenPath)
	if err != nil {
		e.t.Fatalf("ReadTokenFile: %v", err)
	}
	return tok
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	c := cookieNamed(rec, "session")
	if c == nil {
		t.Fatalf("no session cookie in response (status %d)", rec.Code)
	}
	return c
}

func setupForm(token, user, pass string) url.Values {
	return url.Values{
		"token":    {token},
		"username": {user},
		"password": {pass},
		"confirm":  {pass},
	}
}

// completeSetup проходит первичную настройку и возвращает session-cookie.
func (e *env) completeSetup(user, pass string) *http.Cookie {
	e.t.Helper()
	rec := e.do("POST", "/setup", setupForm(e.token(), user, pass))
	if rec.Code != http.StatusSeeOther {
		e.t.Fatalf("POST /setup = %d, want 303; body: %s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/dashboard" {
		e.t.Fatalf("POST /setup location = %q, want /dashboard", loc)
	}
	return sessionCookie(e.t, rec)
}

// loginPOST выполняет вход и возвращает session-cookie (успех = 303).
func (e *env) loginPOST(user, pass string, cookies ...*http.Cookie) *http.Cookie {
	e.t.Helper()
	rec := e.do("POST", "/login", url.Values{"username": {user}, "password": {pass}}, cookies...)
	if rec.Code != http.StatusSeeOther {
		e.t.Fatalf("POST /login = %d, want 303; body: %s", rec.Code, rec.Body.String())
	}
	return sessionCookie(e.t, rec)
}

// fingerprint — снимок всего читаемого состояния store для инварианта
// «GET/HEAD/OPTIONS ничего не меняют».
func (e *env) fingerprint() string {
	e.t.Helper()
	type snap struct {
		Meta     store.Meta
		Admin    store.Admin
		AdminOK  bool
		Boot     store.BootstrapToken
		BootOK   bool
		Clients  []store.Client
		Events   []store.Event
		Metrics  []store.Metric
		Quotas   []store.Quota
		Limits   []store.Limits
		Counters []store.Counters
	}
	var s snap
	var err error
	if s.Meta, err = e.st.Meta(); err != nil {
		e.t.Fatalf("Meta: %v", err)
	}
	if s.Admin, s.AdminOK, err = e.st.GetAdmin(); err != nil {
		e.t.Fatalf("GetAdmin: %v", err)
	}
	if s.Boot, s.BootOK, err = e.st.GetBootstrapToken(); err != nil {
		e.t.Fatalf("GetBootstrapToken: %v", err)
	}
	if s.Clients, err = e.st.ListClients(); err != nil {
		e.t.Fatalf("ListClients: %v", err)
	}
	if s.Events, err = e.st.ListEvents(0); err != nil {
		e.t.Fatalf("ListEvents: %v", err)
	}
	if s.Metrics, err = e.st.ListMetrics(time.Time{}); err != nil {
		e.t.Fatalf("ListMetrics: %v", err)
	}
	for _, c := range s.Clients {
		if q, ok, err := e.st.GetQuota(c.ID); err != nil {
			e.t.Fatalf("GetQuota: %v", err)
		} else if ok {
			s.Quotas = append(s.Quotas, q)
		}
		if l, ok, err := e.st.GetLimits(c.ID); err != nil {
			e.t.Fatalf("GetLimits: %v", err)
		} else if ok {
			s.Limits = append(s.Limits, l)
		}
		if c2, ok, err := e.st.GetCounters(c.ID); err != nil {
			e.t.Fatalf("GetCounters: %v", err)
		} else if ok {
			s.Counters = append(s.Counters, c2)
		}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		e.t.Fatalf("marshal fingerprint: %v", err)
	}
	return string(raw)
}

// ---------- bootstrap gate и жизненный цикл /setup ----------

func TestBootstrapGateBeforeSetup(t *testing.T) {
	e := newEnv(t)

	// Все пути (кроме исключений) → 303 /setup.
	for _, target := range []string{"/", "/dashboard", "/clients", "/settings", "/login", "/nope"} {
		rec := e.do("GET", target, nil)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/setup" {
			t.Errorf("GET %s = %d loc %q, want 303 /setup", target, rec.Code, rec.Header().Get("Location"))
		}
	}
	rec := e.do("POST", "/logout", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/setup" {
		t.Errorf("POST /logout = %d, want 303 /setup", rec.Code)
	}

	// Исключения gate.
	if rec := e.do("GET", "/setup", nil); rec.Code != http.StatusOK {
		t.Errorf("GET /setup = %d, want 200", rec.Code)
	}
	if rec := e.do("GET", "/static/css/panel.css", nil); rec.Code != http.StatusOK {
		t.Errorf("GET /static = %d, want 200", rec.Code)
	}
	rec = e.do("GET", "/status", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "present") {
		t.Errorf("GET /status = %d %q, want 200 JSON с present (поведение Этапа 1)", rec.Code, rec.Body.String())
	}
}

func TestSetupLifecycle(t *testing.T) {
	e := newEnv(t)
	tok := e.token() // запоминаем до удаления файла после настройки

	// Неверный токен → 200 c err.token_invalid (до валидации остальных полей).
	rec := e.do("POST", "/setup", setupForm("awgb_wrongtoken", testUser, testPass))
	if rec.Code != http.StatusOK {
		t.Fatalf("bad token: status = %d, want 200", rec.Code)
	}
	if want := i18n.T(i18n.LangRU, "err.token_invalid"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("bad token: body lacks %q", want)
	}

	// Валидный токен, слабый пароль → 200 c err.password_weak.
	rec = e.do("POST", "/setup", setupForm(tok, testUser, "short12"))
	if rec.Code != http.StatusOK {
		t.Fatalf("weak password: status = %d, want 200", rec.Code)
	}
	if want := i18n.T(i18n.LangRU, "err.password_weak"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("weak password: body lacks %q", want)
	}

	// Успех.
	cookie := e.completeSetup(testUser, testPass)

	// Файл токена удалён, admin создан с argon2id-хешем (не plaintext).
	if _, err := os.Stat(e.tokenPath); !os.IsNotExist(err) {
		t.Errorf("token file still exists: %v", err)
	}
	admin, found, err := e.st.GetAdmin()
	if err != nil || !found {
		t.Fatalf("GetAdmin: found=%v err=%v", found, err)
	}
	if !strings.HasPrefix(admin.PasswordHash, "argon2id$v=19$") {
		t.Errorf("password hash = %q, want argon2id$v=19 prefix", admin.PasswordHash)
	}
	if admin.PasswordHash == testPass || !auth.Verify(testPass, admin.PasswordHash) {
		t.Error("stored hash does not verify the setup password")
	}
	boot, _, _ := e.st.GetBootstrapToken()
	if boot.UsedAt == nil {
		t.Error("bootstrap token not marked used")
	}

	// После настройки: /setup → 404 (GET), повтор POST → 409 (гонка/повтор).
	if rec := e.do("GET", "/setup", nil); rec.Code != http.StatusNotFound {
		t.Errorf("GET /setup after setup = %d, want 404", rec.Code)
	}
	rec = e.do("POST", "/setup", setupForm(tok, "seconduser", testPass))
	if rec.Code != http.StatusConflict {
		t.Errorf("POST /setup after setup = %d, want 409", rec.Code)
	}

	// Сессия настройки авторизована: / и /dashboard доступны.
	if rec := e.do("GET", "/", nil, cookie); rec.Code != http.StatusSeeOther ||
		rec.Header().Get("Location") != "/dashboard" {
		t.Errorf("GET / = %d loc %q, want 303 /dashboard", rec.Code, rec.Header().Get("Location"))
	}
	rec = e.do("GET", "/dashboard", nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), testUser) {
		t.Errorf("GET /dashboard = %d, lacks username or wrong status", rec.Code)
	}
	// Без cookie — редирект на логин с next.
	rec = e.do("GET", "/dashboard", nil)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(loc, "/login?next=") {
		t.Errorf("GET /dashboard anon = %d loc %q, want 303 /login?next=…", rec.Code, loc)
	}
}

func TestSetupRaceSecondGets409(t *testing.T) {
	e := newEnv(t)
	tok := e.token()

	const n = 2
	var wg sync.WaitGroup
	start := make(chan struct{})
	codes := make([]int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			rec := e.do("POST", "/setup", setupForm(tok, testUser, testPass))
			codes[i] = rec.Code
		}(i)
	}
	close(start)
	wg.Wait()

	var okCount, conflict int
	for _, c := range codes {
		switch c {
		case http.StatusSeeOther:
			okCount++
		case http.StatusConflict:
			conflict++
		default:
			t.Errorf("unexpected status %d in race (codes=%v)", c, codes)
		}
	}
	if okCount != 1 || conflict != 1 {
		t.Fatalf("race codes = %v, want one 303 and one 409", codes)
	}
	if _, found, err := e.st.GetAdmin(); err != nil || !found {
		t.Fatalf("admin missing after race: found=%v err=%v", found, err)
	}
}

// ---------- login/logout, ротация и инвалидация сессий ----------

func TestLoginFlowRotationAndInvalidation(t *testing.T) {
	e := newEnv(t)
	e.completeSetup(testUser, testPass)

	// Сохранение ?next= через сессию (шаблон формы фиксирован).
	rec := e.do("GET", "/login?next=/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /login?next = %d", rec.Code)
	}
	stash := sessionCookie(t, rec)

	// Неверный пароль → 200 c generic-ошибке.
	rec = e.do("POST", "/login", url.Values{"username": {testUser}, "password": {"WrongPassword12345"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("wrong password: status = %d", rec.Code)
	}
	wrongMsg := i18n.T(i18n.LangRU, "err.credentials")
	if !strings.Contains(rec.Body.String(), wrongMsg) {
		t.Errorf("wrong password body lacks %q", wrongMsg)
	}

	// Неизвестный логин → ТОТ ЖЕ generic-ответ (анти-enumeration).
	recUnknown := e.do("POST", "/login", url.Values{"username": {"ghostuser"}, "password": {"WrongPassword12345"}})
	if recUnknown.Code != http.StatusOK {
		t.Fatalf("unknown user: status = %d", recUnknown.Code)
	}
	if !strings.Contains(recUnknown.Body.String(), wrongMsg) {
		t.Errorf("unknown user body lacks %q", wrongMsg)
	}

	// Успех: next сохранён → редирект на /settings, токен ротирован.
	rec = e.do("POST", "/login", url.Values{"username": {testUser}, "password": {testPass}}, stash)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings" {
		t.Fatalf("login = %d loc %q, want 303 /settings", rec.Code, rec.Header().Get("Location"))
	}
	after := sessionCookie(t, rec)
	if after.Value == stash.Value {
		t.Error("session token not rotated on login")
	}

	// Выход: 303 /login, cookie очищается, старая сессия инвалидирована.
	rec = e.do("POST", "/logout", nil, after)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("logout = %d loc %q", rec.Code, rec.Header().Get("Location"))
	}
	if cleared := cookieNamed(rec, "session"); cleared == nil || cleared.Value != "" {
		t.Error("session cookie not cleared on logout")
	}
	rec = e.do("GET", "/dashboard", nil, after)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(loc, "/login?next=") {
		t.Errorf("old session after logout = %d loc %q, want 303 /login?next=…", rec.Code, loc)
	}

	// Без cookie — тот же редирект.
	rec = e.do("GET", "/dashboard", nil)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther ||
		!strings.HasPrefix(loc, "/login?next=") {
		t.Errorf("anon /dashboard = %d loc %q", rec.Code, loc)
	}
}

func TestNextOpenRedirectRejected(t *testing.T) {
	e := newEnv(t)
	e.completeSetup(testUser, testPass)

	// Мусорный next не сохраняется в сессию: GET /login не создаёт cookie
	// (stashing отклонён validNext), логин без next → 303 "/".
	for _, bad := range []string{"//evil.example", "http://evil.example", "/\\evil"} {
		rec := e.do("GET", "/login?next="+url.QueryEscape(bad), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /login?next=%s = %d", bad, rec.Code)
		}
		if c := cookieNamed(rec, "session"); c != nil {
			t.Errorf("invalid next %q was stashed into session", bad)
		}
		rec = e.do("POST", "/login", url.Values{"username": {testUser}, "password": {testPass}})
		if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != "/" {
			t.Errorf("login after bad next %q: %d loc %q, want 303 /", bad, rec.Code, loc)
		}
		// Одна попытка на кейс; лимит 5/мин не превышается (3 из 5).
	}
}

// ---------- rate limiting ----------

func TestRateLimit429(t *testing.T) {
	e := newEnv(t)
	e.completeSetup(testUser, testPass)

	// Ключ sha256(ip‖username) общий для POST /login и /setup (ТЗ §7.4):
	// настройка с testUser уже заняла 1 из 5 слотов текущего окна — далее
	// 4 попытки проходят, 5-я (6-я суммарно) → 429 с Retry-After и generic-телом.
	for i := 0; i < 4; i++ {
		rec := e.do("POST", "/login", url.Values{"username": {testUser}, "password": {"WrongPassword12345"}})
		if rec.Code != http.StatusOK {
			t.Fatalf("attempt %d: status = %d, want 200", i+1, rec.Code)
		}
	}
	rec := e.do("POST", "/login", url.Values{"username": {testUser}, "password": {"WrongPassword12345"}})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("next attempt: status = %d, want 429", rec.Code)
	}
	if ra := rec.Header().Get("Retry-After"); ra != "60" {
		t.Errorf("Retry-After = %q, want 60", ra)
	}
	body := rec.Body.String()
	if !strings.Contains(body, i18n.T(i18n.LangRU, "err.rate_limited")) {
		t.Errorf("429 body lacks generic message: %q", body)
	}
	if strings.Contains(body, i18n.T(i18n.LangRU, "err.credentials")) {
		t.Errorf("429 body leaks credential message: %q", body)
	}

	// Другой логин не заблокирован pair-ключом.
	rec = e.do("POST", "/login", url.Values{"username": {"otheruser"}, "password": {"WrongPassword12345"}})
	if rec.Code != http.StatusOK {
		t.Errorf("other username: status = %d, want 200 (парный ключ различается)", rec.Code)
	}

	// Мягкий IP-лимит 20/мин: перебор разных логинов упирается в 429 по IP.
	limited := false
	for i := 0; i < 30 && !limited; i++ {
		u := fmt.Sprintf("user%02d", i)
		rec := e.do("POST", "/login", url.Values{"username": {u}, "password": {"WrongPassword12345"}})
		if rec.Code == http.StatusTooManyRequests {
			limited = true
		}
	}
	if !limited {
		t.Error("IP limit 20/min not reached by distinct-username flood")
	}
}

// ---------- cookie-флаги ----------

func TestCookieFlags(t *testing.T) {
	e := newEnv(t)
	setupCookie := e.completeSetup(testUser, testPass)

	// Session cookie: HttpOnly, SameSite=Lax, Path=/, без Secure (auto + http).
	if setupCookie.HttpOnly != true {
		t.Error("session cookie is not HttpOnly")
	}
	if setupCookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("session SameSite = %v, want Lax", setupCookie.SameSite)
	}
	if setupCookie.Path != "/" {
		t.Errorf("session Path = %q, want /", setupCookie.Path)
	}
	if setupCookie.Secure {
		t.Error("session Secure = true on plain http (auto)")
	}

	// Theme cookie: НЕ HttpOnly (пишет panel.js), SameSite=Lax, Path=/.
	rec := e.do("POST", "/settings/theme", url.Values{"theme": {"dark"}}, setupCookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST theme = %d", rec.Code)
	}
	theme := cookieNamed(rec, "theme")
	if theme == nil {
		t.Fatal("no theme cookie")
	}
	if theme.HttpOnly {
		t.Error("theme cookie must not be HttpOnly")
	}
	if theme.SameSite != http.SameSiteLaxMode || theme.Path != "/" {
		t.Errorf("theme flags: SameSite=%v Path=%q", theme.SameSite, theme.Path)
	}
	if theme.Secure {
		t.Error("theme Secure = true on plain http")
	}
	if theme.MaxAge <= 0 {
		t.Errorf("theme MaxAge = %d, want > 0", theme.MaxAge)
	}

	// Lang cookie: HttpOnly допустим (пишет только сервер).
	rec = e.do("POST", "/settings/lang", url.Values{"lang": {"en"}}, setupCookie)
	lang := cookieNamed(rec, "lang")
	if lang == nil {
		t.Fatal("no lang cookie")
	}
	if lang.Value != "en" || lang.Path != "/" || lang.SameSite != http.SameSiteLaxMode {
		t.Errorf("lang cookie = %+v", lang)
	}

	// SECURE_COOKIE=true → Secure у session И theme.
	e2 := newEnv(t, map[string]string{"SECURE_COOKIE": "true"})
	c2 := e2.completeSetup(testUser, testPass)
	if !c2.Secure {
		t.Error("SECURE_COOKIE=true: session cookie not Secure")
	}
	rec = e2.do("POST", "/settings/theme", url.Values{"theme": {"light"}}, c2)
	if th := cookieNamed(rec, "theme"); th == nil || !th.Secure {
		t.Errorf("SECURE_COOKIE=true: theme cookie not Secure (%+v)", th)
	}
}

// ---------- инвариант безопасных методов ----------

func TestSafeMethodsDoNotMutateStore(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	// Наполняем store представительными записями (клиент + quota/limits).
	// id в формате доменного валидатора (16 hex), чтобы GET-экспорт действительно
	// доходил до обработчиков, а не отваливался на валидации пути.
	now := time.Now()
	const safeID = "0123456789abcdef"
	client := store.Client{
		ID: safeID, Name: "laptop", VPNIP: "10.8.1.2",
		PublicKey: "PUBKEY1", PrivateKey: "PRIVKEY1", Enabled: true,
	}
	if err := e.st.CreateClient(client, now); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	if err := e.st.PutQuota(store.Quota{ClientID: safeID, LimitBytes: 1 << 30, Period: store.QuotaPeriodDaily, PeriodStart: now}); err != nil {
		t.Fatalf("PutQuota: %v", err)
	}
	if err := e.st.PutLimits(store.Limits{ClientID: safeID, DownMbps: 100, UpMbps: 50, Enabled: true}); err != nil {
		t.Fatalf("PutLimits: %v", err)
	}

	targets := []string{
		"/", "/setup", "/login", "/login?next=/dashboard", "/dashboard",
		"/dashboard/status", "/clients", "/server", "/monitoring", "/settings",
		"/settings/password", "/settings/theme", "/settings/lang", "/logout",
		// Backup (Этап 6, пакет 6.1c): GET — только чтение (контракт §15).
		"/settings/backup", "/settings/backup/",
		"/setup", "/status", "/static/css/panel.css", "/static/js/panel.js",
		"/nope", "/dashboard/extra",
		// Экспорт клиентов (Этап 3): только чтение, включая ветки ошибок 404/409.
		"/clients/zip", "/clients/reconcile",
		"/clients/" + safeID + "/conf", "/clients/" + safeID + "/vpn",
		"/clients/" + safeID + "/qr", "/clients/ffffffffffffffff/conf",
	}
	methods := []string{http.MethodGet, http.MethodHead, http.MethodOptions}

	before := e.fingerprint()
	for _, m := range methods {
		for _, p := range targets {
			// Без cookie (аноним) и с авторизованной сессией.
			e.do(m, p, nil)
			e.do(m, p, nil, cookie)
		}
	}
	after := e.fingerprint()
	if before != after {
		t.Fatalf("store changed by safe methods:\nbefore=%s\nafter=%s", before, after)
	}
}

// ---------- cross-origin protection ----------

func TestCrossOriginProtection(t *testing.T) {
	e := newEnv(t, map[string]string{"TRUSTED_ORIGINS": "http://partner.example"})
	cookie := e.completeSetup(testUser, testPass)

	// Sec-Fetch-Site: cross-site → 403 (мутация POST).
	req := httptest.NewRequest("POST", "/login",
		strings.NewReader(url.Values{"username": {testUser}, "password": {testPass}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Errorf("cross-site POST = %d, want 403", w.Code)
	}

	// Без Sec-Fetch-Site, Origin не совпадает с Host → 403 (старый браузер).
	req = httptest.NewRequest("POST", "/login",
		strings.NewReader(url.Values{"username": {testUser}, "password": {testPass}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://evil.example")
	w = httptest.NewRecorder()
	e.handler.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Errorf("origin-mismatch POST = %d, want 403", w.Code)
	}

	// GET — безопасный метод: cross-site заголовок не запрещает.
	if rec := e.do("GET", "/dashboard", nil, cookie); rec.Code == http.StatusForbidden {
		t.Errorf("GET with cross-site semantics blocked: %d", rec.Code)
	}

	// Same-origin POST разрешён (200/303).
	req = httptest.NewRequest("POST", "/login",
		strings.NewReader(url.Values{"username": {testUser}, "password": {testPass}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	w = httptest.NewRecorder()
	e.handler.ServeHTTP(w, req)
	if w.Code == http.StatusForbidden {
		t.Errorf("same-origin POST blocked: %d", w.Code)
	}

	// Доверенный Origin из TRUSTED_ORIGINS разрешён.
	req = httptest.NewRequest("POST", "/login",
		strings.NewReader(url.Values{"username": {testUser}, "password": {testPass}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://partner.example")
	w = httptest.NewRecorder()
	e.handler.ServeHTTP(w, req)
	if w.Code == http.StatusForbidden {
		t.Errorf("trusted origin POST blocked: %d", w.Code)
	}
}

// ---------- секреты в логах ----------

func TestNoSecretsInLogs(t *testing.T) {
	e := newEnv(t)
	token := e.token()
	cookie := e.completeSetup(testUser, testPass)

	e.do("GET", "/login?next=/dashboard", nil)
	e.do("POST", "/login", url.Values{"username": {testUser}, "password": {testPass}})
	e.do("GET", "/dashboard", nil, cookie)
	e.do("POST", "/settings/theme", url.Values{"theme": {"dark"}}, cookie)
	e.do("POST", "/settings/password", url.Values{
		"current_password": {testPass},
		"new_password":     {"NewSecretPassphrase1"},
		"confirm_password": {"NewSecretPassphrase1"},
	}, cookie)
	e.do("POST", "/logout", nil, cookie)
	e.do("POST", "/login", url.Values{"username": {testUser}, "password": {"WrongPassword12345"}})

	logs := e.logs.String()
	// Указатель в логах есть.
	if !strings.Contains(logs, "первичная настройка") {
		t.Error("log lacks bootstrap pointer hint")
	}
	// Секретов нет.
	secrets := []string{
		token,
		TokenSHA256Hex(token),
		testPass,
		"NewSecretPassphrase1",
		"argon2id$v=19$",
	}
	for _, s := range secrets {
		if strings.Contains(logs, s) {
			t.Errorf("secret %q leaked into logs", s)
		}
	}
}

// ---------- смена пароля ----------

func TestPasswordChange(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	// Неверный текущий пароль → err.current_password.
	rec := e.do("POST", "/settings/password", url.Values{
		"current_password": {"WrongCurrent12345"},
		"new_password":     {"new-correct-horse"},
		"confirm_password": {"new-correct-horse"},
	}, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("wrong current: status = %d", rec.Code)
	}
	if want := i18n.T(i18n.LangRU, "err.current_password"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("body lacks %q", want)
	}

	// Слабый новый пароль → err.password_weak.
	rec = e.do("POST", "/settings/password", url.Values{
		"current_password": {testPass},
		"new_password":     {"short12"},
		"confirm_password": {"short12"},
	}, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("weak new: status = %d", rec.Code)
	}
	if want := i18n.T(i18n.LangRU, "err.password_weak"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("body lacks %q", want)
	}

	// Успех: 303 /settings, ротация своей сессии, flash успеха.
	rec = e.do("POST", "/settings/password", url.Values{
		"current_password": {testPass},
		"new_password":     {"NewSecretPassphrase1"},
		"confirm_password": {"NewSecretPassphrase1"},
	}, cookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings" {
		t.Fatalf("password change = %d loc %q", rec.Code, rec.Header().Get("Location"))
	}
	rotated := sessionCookie(t, rec)
	if rotated.Value == cookie.Value {
		t.Error("session not rotated on password change")
	}

	// Flash виден на следующем GET /settings.
	rec = e.do("GET", "/settings", nil, rotated)
	if want := i18n.T(i18n.LangRU, "flash.password_changed"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("settings page lacks flash %q", want)
	}

	// Новый пароль работает после re-login, старый — нет.
	rec = e.do("POST", "/login", url.Values{"username": {testUser}, "password": {testPass}})
	if rec.Code != http.StatusOK {
		t.Errorf("old password after change: status = %d, want 200 (отказ)", rec.Code)
	}
	rec = e.do("POST", "/login", url.Values{"username": {testUser}, "password": {"NewSecretPassphrase1"}})
	if rec.Code != http.StatusSeeOther {
		t.Errorf("new password login: status = %d, want 303", rec.Code)
	}
}

// ---------- язык и тема: валидация ----------

func TestThemeAndLangValidation(t *testing.T) {
	e := newEnv(t)
	cookie := e.completeSetup(testUser, testPass)

	// Невалидная тема → flash ошибки на следующем GET, cookie не меняется.
	rec := e.do("POST", "/settings/theme", url.Values{"theme": {"rainbow"}}, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("invalid theme = %d", rec.Code)
	}
	if c := cookieNamed(rec, "theme"); c != nil {
		t.Errorf("theme cookie set for invalid value: %+v", c)
	}
	rec = e.do("GET", "/settings", nil, cookie)
	if want := i18n.T(i18n.LangRU, "flash.error"); !strings.Contains(rec.Body.String(), want) {
		t.Errorf("page lacks flash error %q", want)
	}

	// Невалидный язык → flash, cookie не меняется.
	rec = e.do("POST", "/settings/lang", url.Values{"lang": {"de"}}, cookie)
	if c := cookieNamed(rec, "lang"); c != nil {
		t.Errorf("lang cookie set for invalid value: %+v", c)
	}

	// Валидный язык → <html lang="en"> (обе cookie: сессия + язык).
	rec = e.do("POST", "/settings/lang", url.Values{"lang": {"en"}}, cookie)
	lang := cookieNamed(rec, "lang")
	if lang == nil {
		t.Fatal("no lang cookie")
	}
	rec = e.do("GET", "/settings", nil, cookie, lang)
	if !strings.Contains(rec.Body.String(), `<html lang="en"`) {
		t.Error("page not rendered in English after lang cookie")
	}
}
