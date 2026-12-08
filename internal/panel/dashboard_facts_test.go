package panel

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"amnezia-ui/internal/awg/awgtest"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/web"
)

// dashboardFacts прогоняет dashboardData через сессионный слой (baseFor
// требует сессию в контексте) — тест проверяет реальный путь сборки фактов,
// не разметку.
func dashboardFacts(t *testing.T, e *env) web.DashboardData {
	t.Helper()
	var (
		data web.DashboardData
		err  error
	)
	h := e.app.loadSession(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		data, err = e.app.dashboardData(r)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if err != nil {
		t.Fatalf("dashboardData: %v", err)
	}
	return data
}

// TestDashboardEndpointEffectiveValue — Endpoint на дашборде: сохранённая
// настройка store важнее SERVER_ENDPOINT, при её отсутствии — env, иначе пусто.
func TestDashboardEndpointEffectiveValue(t *testing.T) {
	t.Run("stored setting wins over env", func(t *testing.T) {
		e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.env.example"})
		if err := e.st.PutSetting(store.KeyServerEndpoint, "vpn.stored.example:443"); err != nil {
			t.Fatalf("PutSetting: %v", err)
		}
		data := dashboardFacts(t, e)
		if data.Server.Endpoint != "vpn.stored.example:443" {
			t.Errorf("Endpoint = %q, want stored value", data.Server.Endpoint)
		}
		// Существующая плитка дашборда рендерит тот же факт.
		sess := e.completeSetup(testUser, testPass)
		body := e.do("GET", "/dashboard", nil, sess).Body.String()
		if !strings.Contains(body, "vpn.stored.example:443") {
			t.Error("dashboard HTML lacks the stored endpoint")
		}
	})

	t.Run("env fallback", func(t *testing.T) {
		e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.env.example"})
		data := dashboardFacts(t, e)
		if data.Server.Endpoint != "vpn.env.example" {
			t.Errorf("Endpoint = %q, want SERVER_ENDPOINT fallback", data.Server.Endpoint)
		}
	})

	t.Run("unset", func(t *testing.T) {
		e := newEnv(t)
		if data := dashboardFacts(t, e); data.Server.Endpoint != "" {
			t.Errorf("Endpoint = %q, want empty", data.Server.Endpoint)
		}
	})
}

// TestDashboardClientCountsDistinguishEnabledAndOnline — Active считает
// включённых, Online — свежие handshake из clients.List; недоступный опрос не
// выдаётся за «0 online» (RuntimeOK=false, Online=0 при живых enabled-счётчиках).
func TestDashboardClientCountsDistinguishEnabledAndOnline(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	now := time.Now()
	add := func(id, ip, pub string, enabled bool) {
		t.Helper()
		c := store.Client{ID: id, Name: id, VPNIP: ip, PublicKey: pub, Enabled: enabled}
		if err := e.st.CreateClient(c, now); err != nil {
			t.Fatalf("CreateClient %s: %v", id, err)
		}
	}
	pubA, pubB, pubC := awgtest.Key(70), awgtest.Key(71), awgtest.Key(72)
	add("c1", "10.8.1.2", pubA, true)  // enabled + fresh handshake
	add("c2", "10.8.1.3", pubB, true)  // enabled, peer отсутствует → offline
	add("c3", "10.8.1.4", pubC, false) // disabled, но runtime видит handshake
	e.fakeAWG.ShowAll = "interface: awg0\n\n" +
		"peer: " + pubA + "\n  allowed ips: 10.8.1.2/32\n" +
		"  latest handshake: 30 seconds ago\n\n" +
		"peer: " + pubC + "\n  allowed ips: 10.8.1.4/32\n" +
		"  latest handshake: 20 seconds ago\n"

	data := dashboardFacts(t, e)
	got := data.Clients
	if got.Total != 3 || got.Active != 2 || got.Online != 2 || !got.RuntimeOK {
		t.Fatalf("counts = %+v, want total=3 active=2 online=2 runtimeOK=true", got)
	}

	// Опрос недоступен: счётчики store не меняются, online не выдумывается.
	e.fakeAWG.Fail["awg show all"] = errors.New("no awg")
	got = dashboardFacts(t, e).Clients
	if got.RuntimeOK {
		t.Error("RuntimeOK = true with failed probe")
	}
	if got.Online != 0 {
		t.Errorf("Online = %d without probe, want 0 (unknown, not offline)", got.Online)
	}
	if got.Total != 3 || got.Active != 2 {
		t.Errorf("store counts changed by probe failure: %+v", got)
	}
}

// TestDashboardTrafficSampleTime — Traffic.At несёт время снимка из
// traffic.Rates(); до первого успешного тика — ноль.
func TestDashboardTrafficSampleTime(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	// A zero-peer interface is a measured zero only when show all confirms the
	// interface exists; an empty command response is incomplete membership.
	e.fakeAWG.ShowAll = "interface: awg0\n"

	data := dashboardFacts(t, e)
	if data.Traffic.CountersOK || !data.Traffic.At.IsZero() {
		t.Fatalf("before first tick: countersOK=%v at=%v, want false/zero",
			data.Traffic.CountersOK, data.Traffic.At)
	}
	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatalf("traffic.Tick: %v", err)
	}
	rates := e.traffic.Rates()
	if !rates.OK || rates.RateAvailable || rates.At.IsZero() {
		t.Fatalf("sample after tick = %+v, want successful sample with time", rates)
	}

	data = dashboardFacts(t, e)
	if !data.Traffic.CountersOK {
		t.Error("CountersOK = false after successful tick")
	}
	if !data.Traffic.At.Equal(rates.At) {
		t.Errorf("Traffic.At = %v, want Rates().At = %v", data.Traffic.At, rates.At)
	}

	if err := e.traffic.Tick(context.Background()); err != nil {
		t.Fatalf("second traffic.Tick: %v", err)
	}
	data = dashboardFacts(t, e)
	if !data.Traffic.RateAvailable || data.Traffic.RxBps != 0 || data.Traffic.TxBps != 0 {
		t.Errorf("stable zero counters must be a measured zero rate: %+v", data.Traffic)
	}

}
