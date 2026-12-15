package panel

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
)

// TestAllEventTypesHaveCatalogKeys — исчерпывающая связка «тип события ↔ ключ
// event.<Type>» по реестру store.AllEventTypes (Этап 3 добавил типы дрейфа и
// применения): ключ обязан быть в ОБОИХ каталогах и содержать ровно один %s —
// Detail подставляется позиционно, лишние/недостающие вербаты дали бы
// %!(EXTRA/MISSING)-мусор в журнале.
func TestAllEventTypesHaveCatalogKeys(t *testing.T) {
	if len(store.AllEventTypes) < 10 {
		t.Fatalf("AllEventTypes = %d entries, registry looks truncated", len(store.AllEventTypes))
	}
	seen := map[string]bool{}
	for _, typ := range store.AllEventTypes {
		if typ == "" {
			t.Error("empty event type in registry")
			continue
		}
		if seen[typ] {
			t.Errorf("duplicate event type %q", typ)
		}
		seen[typ] = true

		key := "event." + typ
		for _, lang := range []string{i18n.LangRU, i18n.LangEN} {
			if !i18n.Has(lang, key) {
				t.Errorf("key %q missing in catalog %q", key, lang)
				continue
			}
			if n := strings.Count(i18n.T(lang, key), "%s"); n != 1 {
				t.Errorf("%s/%s: %%s count = %d, want exactly 1 (Detail)", lang, key, n)
			}
		}
	}
}

// TestNewClientEventsLocalizedInBothLanguages — новые события Этапа 3
// (обновление/включение/отключение, сбой применения, дрейф реконсиляции)
// приходят на дашборд переведёнными в ОБОИХ языках; все пишутся настоящими
// писателями (store/service), Detail — языко-нейтральные параметры.
func TestNewClientEventsLocalizedInBothLanguages(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	ctx := context.Background()

	// 1-2. создание клиента (существующий тип, тоже проверяем).
	id, _ := e.createClient(t, sess, url.Values{"name": {"alice"}})
	// 3. обновление метаданных.
	if err := e.svc.UpdateMetadata(ctx, id, "alice-2", "notes"); err != nil {
		t.Fatalf("UpdateMetadata: %v", err)
	}
	// 4-5. отключение/включение.
	if err := e.svc.SetEnabled(ctx, id, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if err := e.svc.SetEnabled(ctx, id, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	// 6. сбой применения (syncconf падает → событие, конфиг откатился).
	syncKey := "bash -c awg syncconf awg0 <(awg-quick strip " +
		filepath.Join(e.dataRoot, "awg0.conf") + ")"
	e.fakeAWG.Fail[syncKey] = errors.New("simulated failure")
	if _, err := e.svc.Create(ctx, clients.CreateInput{Name: "doomed"}); err == nil {
		t.Fatal("expected create failure")
	}
	delete(e.fakeAWG.Fail, syncKey)

	// 7. дрейф для реконсиляции: rogue-peer, запись без секции, runtime-only.
	rogue := "10.8.1.99/32"
	lost := store.Client{
		ID: "bbbbbbbbbbbbbbbb", Name: "lost", VPNIP: "10.8.1.60",
		PublicKey: awgtest.Key(72), Enabled: true,
	}
	if err := e.st.CreateClient(lost, time.Now()); err != nil {
		t.Fatalf("seed lost: %v", err)
	}
	confPath := filepath.Join(e.dataRoot, "awg0.conf")
	confBytes, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatal(err)
	}
	roguePub := awgtest.Key(71)
	rogueSection := "[Peer]\nPublicKey = " + roguePub + "\nPresharedKey = " + awgtest.Key(4) +
		"\nAllowedIPs = " + rogue + "\n\n"
	if err := os.WriteFile(confPath, append(confBytes, []byte(rogueSection)...), 0o600); err != nil {
		t.Fatal(err)
	}
	// Интерфейс: rogue применён + чужой runtime-peer; секция alice НЕ применена.
	e.fakeAWG.ShowAll = "interface: awg0\n\n" +
		"peer: " + roguePub + "\n  allowed ips: " + rogue + "\n\n" +
		"peer: " + awgtest.Key(73) + "\n  allowed ips: 10.8.1.77/32\n"
	if _, err := e.svc.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}

	cases := []struct {
		lang string
		want []string
	}{
		{"", []string{
			`Клиент "alice-2" обновлён`,
			`Клиент "alice-2" (10.8.1.1) отключён`,
			`Клиент "alice-2" (10.8.1.1) включён`,
			`Не удалось применить конфигурацию (create)`,
			`Peer в конфиге без записи клиента панели: ` + rogue,
			`Клиент "lost" (10.8.1.60) отмечен включённым, но его peer отсутствует в конфиге`,
			`Peer есть в интерфейсе, но отсутствует в конфиге: 10.8.1.77/32`,
			`Peer есть в конфиге, но не применился в интерфейсе: 10.8.1.1/32`,
		}},
		{i18n.LangEN, []string{
			`Client "alice-2" updated`,
			`Client "alice-2" (10.8.1.1) disabled`,
			`Client "alice-2" (10.8.1.1) enabled`,
			`Failed to apply configuration (create)`,
			`Peer in the config without a panel client record: ` + rogue,
			`Client "lost" (10.8.1.60) is enabled but its peer is missing from the config`,
			`Peer is present in the interface but missing from the config: 10.8.1.77/32`,
			`Peer is in the config but was not applied to the interface: 10.8.1.1/32`,
		}},
	}
	for _, tc := range cases {
		cookies := []*http.Cookie{sess}
		if tc.lang != "" {
			cookies = append(cookies, &http.Cookie{Name: CookieLang, Value: tc.lang})
		}
		rec := e.do("GET", "/dashboard", nil, cookies...)
		if rec.Code != http.StatusOK {
			t.Fatalf("%q: GET /dashboard = %d", tc.lang, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range tc.want {
			if !strings.Contains(body, html.EscapeString(want)) {
				t.Errorf("%q: dashboard lacks localized event %q", tc.lang, want)
			}
		}
	}
}

// clientsCountUnavailableStore — подсчёт клиентов недоступен (сбой чтения
// store); остальные операции живы.
type clientsCountUnavailableStore struct{ store.Store }

func (f clientsCountUnavailableStore) ListClients() ([]store.Client, error) {
	return nil, errors.New("simulated clients read failure")
}

// TestHPKRegeneratedCountUnknownLocalized — событие регенерации БЕЗ доступного
// подсчёта клиентов переводится в ОБОИХ языках фразой без числового факта:
// в слот %s подставляется маркер «нет данных», а не 0 (ТЗ §3.4; контракт §7:
// Message собирает вызывающая сторона через i18n.T по Type).
func TestHPKRegeneratedCountUnknownLocalized(t *testing.T) {
	e := newEnvWithStore(t, func(inner store.Store) store.Store {
		return clientsCountUnavailableStore{Store: inner}
	}, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)

	if rec := e.do("POST", "/server/hpk", url.Values{"confirm": {"regenerate"}}, sess); rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /server/hpk = %d, want 303; body: %s", rec.Code, rec.Body.String())
	}
	evs := e.events(t, store.EventHPKRegeneratedCountUnknown)
	if len(evs) != 1 || evs[0].Detail != "—" || evs[0].Severity != store.SeverityWarning {
		t.Fatalf("events = %+v", evs)
	}
	for _, tc := range []struct{ lang, want string }{
		{i18n.LangRU, "Обновлён HeaderProtectionKey — перевыпустите клиентские конфиги (число клиентов: —)"},
		{i18n.LangEN, "HeaderProtectionKey regenerated — reissue client configs (client count: —)"},
	} {
		if got := eventMessage(tc.lang, evs[0]); got != tc.want {
			t.Errorf("%s: message = %q, want %q", tc.lang, got, tc.want)
		}
	}
}

// TestDashboardEventsLocalizedInBothLanguages — события журнала приходят на
// дашборд переведёнными на язык запроса в ОБОИХ языках (ТЗ §9.3/критерий 15;
// контракт §7: EventItem.Message переводит вызывающая сторона через i18n.T).
// События пишутся настоящими записителями store — тест связывает нейтральный
// формат Detail с ключами event.<type> в каталогах: англоязычный Detail или
// untranslated-вывод ломают точные локализованные фразы.
func TestDashboardEventsLocalizedInBothLanguages(t *testing.T) {
	e := newEnv(t)
	sess := e.completeSetup(testUser, testPass) // событие bootstrap_completed

	mustStore := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("store: %v", err)
		}
	}
	client := func(id, name, ip string) store.Client {
		return store.Client{ID: id, Name: name, VPNIP: ip, PublicKey: "PUB-" + id, Enabled: true}
	}
	now := time.Now()

	// client_created ×3 и client_deleted — реальные записи store.
	mustStore(e.st.CreateClient(client("c1", "alpha", "10.8.1.2"), now))
	mustStore(e.st.CreateClient(client("c2", "bravo", "10.8.1.3"), now))
	mustStore(e.st.CreateClient(client("c3", "charlie", "10.8.1.4"), now))
	mustStore(e.st.DeleteClient("c3", now))

	// quota_warned (800 ≥ 80% от 1000) и quota_exceeded (1000 ≥ 1000).
	mustStore(e.st.PutQuota(store.Quota{ClientID: "c1", LimitBytes: 1000, Period: store.QuotaPeriodDaily}))
	mustStore(e.st.PutQuota(store.Quota{ClientID: "c2", LimitBytes: 1000, Period: store.QuotaPeriodDaily}))
	_, tickErr := e.st.ApplyTick([]store.CounterUpdate{
		{ClientID: "c1", RXBytes: 800, RXDelta: 800},
		{ClientID: "c2", RXBytes: 1000, RXDelta: 1000},
	}, now)
	mustStore(tickErr)

	cases := []struct {
		name string
		lang string // "" — язык по умолчанию (ru)
		want []string
	}{
		{"ru", "", []string{
			`Создана учётная запись администратора "` + testUser + `"; bootstrap-токен использован`,
			`Создан клиент "alpha" (10.8.1.2)`,
			`Удалён клиент "charlie" (10.8.1.4)`,
			`Использовано/лимит: 800/1000 байт — достигнут порог квоты`,
			`Использовано/лимит: 1000/1000 байт — квота исчерпана, клиент отключён`,
		}},
		{"en", i18n.LangEN, []string{
			`Administrator account "` + testUser + `" created; bootstrap token consumed`,
			`Client "alpha" (10.8.1.2) created`,
			`Client "charlie" (10.8.1.4) deleted`,
			`Used/limit: 800/1000 bytes — quota threshold reached`,
			`Used/limit: 1000/1000 bytes — quota exhausted, client disabled`,
		}},
	}
	for _, tc := range cases {
		cookies := []*http.Cookie{sess}
		if tc.lang != "" {
			cookies = append(cookies, &http.Cookie{Name: CookieLang, Value: tc.lang})
		}
		rec := e.do("GET", "/dashboard", nil, cookies...)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: GET /dashboard = %d", tc.name, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range tc.want {
			if !strings.Contains(body, html.EscapeString(want)) {
				t.Errorf("%s: dashboard lacks localized event %q", tc.name, want)
			}
		}
	}
}

// TestDashboardEventLinkMatrix — #42: dashboardData assigns each
// warning/error event its action link (known client wins over the
// type-based server/settings fallbacks; info and unmapped types get no
// link). PeerOrphan and TCRestoreFailed intentionally map to no link
// (polish-package evidence). Events are seeded in two batches because
// dashboardData lists only the newest 10.
func TestDashboardEventLinkMatrix(t *testing.T) {
	e := newEnv(t)
	knownID := "0123456789abcdef"
	unknownID := "ffffffffffffffff"
	now := time.Now()
	if err := e.st.CreateClient(store.Client{
		ID: knownID, Name: "alpha", VPNIP: "10.8.1.2",
		PublicKey: awgtest.Key(70), Enabled: true,
	}, now); err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	type linkCase struct {
		name       string
		typ        string
		severity   string
		clientID   string
		wantHref   string
		wantLabelK string // i18n key for the expected label; "" iff no link
	}
	cases := []linkCase{
		{"known-client-quota", store.EventQuotaWarned, store.SeverityWarning, knownID, "/clients#manage-" + knownID, "clients.manage"},
		{"drift-known-client-precedence", store.EventPeerRuntimeDrift, store.SeverityWarning, knownID, "/clients#manage-" + knownID, "clients.manage"},
		{"server-apply-failed", store.EventServerApplyFailed, store.SeverityError, "", "/server", "nav.server"},
		{"config-apply-failed-unknown-client", store.EventConfigApplyFailed, store.SeverityError, unknownID, "/server", "nav.server"},
		{"unknown-client-quota", store.EventQuotaWarned, store.SeverityWarning, unknownID, "", ""},
		{"info-event-known-client", store.EventConfigApplyFailed, store.SeverityInfo, knownID, "", ""},
	}
	rest := []linkCase{
		{"backup-apply-failed", store.EventBackupApplyFailed, store.SeverityError, "", "/settings#settings-restore-form", "nav.settings"},
		{"hpk-regenerated", store.EventHPKRegenerated, store.SeverityWarning, "", "/server#hpk-section", "nav.server"},
		{"hpk-regenerated-count-unknown", store.EventHPKRegeneratedCountUnknown, store.SeverityWarning, "", "/server#hpk-section", "nav.server"},
		{"peer-orphan-no-link", store.EventPeerOrphan, store.SeverityWarning, "", "", ""},
		{"tc-restore-failed-no-link", store.EventTCRestoreFailed, store.SeverityError, "", "", ""},
	}

	seed := func(batch []linkCase, base time.Time) {
		t.Helper()
		for i, tc := range batch {
			ev := store.Event{
				Type: tc.typ, Severity: tc.severity, ClientID: tc.clientID,
				Detail: "case-" + tc.name,
			}
			if err := e.st.AppendEvent(ev, base.Add(time.Duration(i)*time.Second)); err != nil {
				t.Fatalf("AppendEvent %s: %v", tc.name, err)
			}
		}
	}
	assertBatch := func(batch []linkCase) {
		t.Helper()
		data := dashboardFacts(t, e)
		byDetail := map[string]int{}
		for i, item := range data.Events {
			for _, tc := range batch {
				if strings.Contains(item.Message, "case-"+tc.name) {
					byDetail[tc.name] = i
				}
			}
		}
		for _, tc := range batch {
			idx, ok := byDetail[tc.name]
			if !ok {
				t.Fatalf("%s: event not in dashboardData items %v", tc.name, data.Events)
			}
			item := data.Events[idx]
			if item.ActionHref != tc.wantHref {
				t.Errorf("%s: ActionHref = %q, want %q", tc.name, item.ActionHref, tc.wantHref)
			}
			wantLabel := ""
			if tc.wantLabelK != "" {
				wantLabel = i18n.T(i18n.LangRU, tc.wantLabelK)
			}
			if item.ActionLabel != wantLabel {
				t.Errorf("%s: ActionLabel = %q, want %q", tc.name, item.ActionLabel, wantLabel)
			}
		}
	}

	seed(cases, now)
	assertBatch(cases)
	seed(rest, now.Add(time.Hour))
	assertBatch(rest)
}
