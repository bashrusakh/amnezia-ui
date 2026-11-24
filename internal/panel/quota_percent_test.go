package panel

import (
	"net/http"
	"net/url"
	"testing"

	"amnezia-ui/internal/store"
)

// TestQuotaPercentAnyLimit — F2: parseQuota принимает суб-ГБ лимиты
// (e2e использует 0.001 GB → limit ≥ 1 байт), поэтому percent обязан
// считаться для ЛЮБОГО принимаемого limit > 0. Прежнее used / (limit/100)
// делило на ноль при limit ∈ [1..99] → panic.
func TestQuotaPercentAnyLimit(t *testing.T) {
	cases := []struct {
		used, limit uint64
		want        int
	}{
		{0, 1, 0},
		{1, 1, 100},
		{33, 99, 33},
		{99, 99, 100},
		{50, 100, 50},
		{850_000_000, 1_000_000_000, 85},
		{1500, 1000, 150}, // исчерпание может превышать 100 (контракт §13.1)
	}
	for _, c := range cases {
		got := quotaInfo(store.Quota{ClientID: "c1", LimitBytes: c.limit,
			UsedRX: c.used, Period: store.QuotaPeriodNone})
		if !got.Configured {
			t.Errorf("quotaInfo(used=%d, limit=%d).Configured = false, want true",
				c.used, c.limit)
		}
		if got.Percent != c.want {
			t.Errorf("quotaInfo(used=%d, limit=%d).Percent = %d, want %d",
				c.used, c.limit, got.Percent, c.want)
		}
	}
}

// TestClientsPageSmallQuotaLimitNoPanic — F2 через handler: GET /clients
// с лимитами 1/99/100 байт (и типичным) обязан отдаваться 200, а не 500 от
// panic в quotaInfo.
func TestClientsPageSmallQuotaLimitNoPanic(t *testing.T) {
	e := newEnv(t, map[string]string{"SERVER_ENDPOINT": "vpn.example.test"})
	sess := e.completeSetup(testUser, testPass)
	id, _ := e.createClient(t, sess, url.Values{"name": {"small"}})

	for _, limit := range []uint64{1, 99, 100, 1_000_000_000} {
		if err := e.st.PutQuota(store.Quota{ClientID: id, LimitBytes: limit,
			Period: store.QuotaPeriodNone, UsedRX: limit - 1}); err != nil {
			t.Fatalf("PutQuota(%d): %v", limit, err)
		}
		rec := e.do("GET", "/clients", nil, sess)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /clients with limit=%d = %d, want 200 (panic → 500)",
				limit, rec.Code)
		}
	}
}
