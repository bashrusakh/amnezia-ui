package panel

import (
	"net/http/httptest"
	"testing"

	"amnezia-ui/internal/config"
)

func TestClientIP(t *testing.T) {
	mk := func(trusted string, env map[string]string) *App {
		m := map[string]string{}
		if trusted != "" {
			m["TRUSTED_PROXY_CIDRS"] = trusted
		}
		for k, v := range env {
			m[k] = v
		}
		cfg, err := config.LoadFrom(func(k string) string { return m[k] })
		if err != nil {
			t.Fatalf("config: %v", err)
		}
		return &App{cfg: cfg}
	}

	cases := []struct {
		name    string
		trusted string
		remote  string
		xff     string
		env     map[string]string
		want    string
	}{
		{
			name: "no trusted proxies: XFF ignored",
			// подделанный XFF не учитывается вовсе
			remote: "203.0.113.7:5000",
			xff:    "10.0.0.1",
			want:   "203.0.113.7",
		},
		{
			name:    "trusted proxy: right-to-left stops at first untrusted",
			trusted: "10.0.0.0/8",
			remote:  "10.0.0.254:443",
			xff:     "198.51.100.9, 10.0.0.3, 10.0.0.2",
			want:    "198.51.100.9",
		},
		{
			name:    "spoofed left entry behind trusted chain is not trusted",
			trusted: "10.0.0.0/8",
			remote:  "10.0.0.254:443",
			// правый XFF — недоверенный клиент: его и берём, «1.2.3.4» слева игнорируется
			xff:  "1.2.3.4, 203.0.113.50",
			want: "203.0.113.50",
		},
		{
			name:    "all hops trusted: leftmost",
			trusted: "10.0.0.0/8",
			remote:  "10.0.0.254:443",
			xff:     "10.0.0.9, 10.0.0.8",
			want:    "10.0.0.9",
		},
		{
			name:    "garbage hop treated as client",
			trusted: "10.0.0.0/8",
			remote:  "10.0.0.254:443",
			xff:     "not-an-ip, 10.0.0.8",
			want:    "not-an-ip",
		},
		{
			name:    "remote not in trusted list: XFF ignored",
			trusted: "10.0.0.0/8",
			remote:  "192.0.2.1:9999",
			xff:     "10.0.0.1",
			want:    "192.0.2.1",
		},
		{
			name:    "no xff header: remote",
			trusted: "10.0.0.0/8",
			remote:  "10.0.0.254:443",
			want:    "10.0.0.254",
		},
		{
			name:    "single ip trusted entry expands to cidr",
			trusted: "192.0.2.10",
			remote:  "192.0.2.10:1234",
			xff:     "203.0.113.1",
			want:    "203.0.113.1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := mk(tc.trusted, tc.env)
			r := httptest.NewRequest("POST", "/login", nil)
			r.RemoteAddr = tc.remote
			if tc.xff != "" {
				r.Header.Set("X-Forwarded-For", tc.xff)
			}
			if got := a.clientIP(r); got != tc.want {
				t.Errorf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSecureCookieModes(t *testing.T) {
	cases := []struct {
		mode   string
		env    map[string]string
		remote string
		xfp    string
		want   bool
	}{
		{mode: "true", want: true},
		{mode: "false", want: false},
		{mode: "auto plain http", want: false},
		{mode: "auto xfp https untrusted proxy", xfp: "https", want: false},
		{
			mode:   "auto xfp https trusted proxy",
			env:    map[string]string{"TRUSTED_PROXY_CIDRS": "192.0.2.0/24"},
			remote: "192.0.2.10:443",
			xfp:    "https",
			want:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			m := map[string]string{"SECURE_COOKIE": stringsMode(tc.mode)}
			for k, v := range tc.env {
				m[k] = v
			}
			cfg, err := config.LoadFrom(func(k string) string { return m[k] })
			if err != nil {
				t.Fatalf("config: %v", err)
			}
			a := &App{cfg: cfg}
			r := httptest.NewRequest("GET", "/", nil)
			if tc.remote != "" {
				r.RemoteAddr = tc.remote
			}
			if tc.xfp != "" {
				r.Header.Set("X-Forwarded-Proto", tc.xfp)
			}
			if got := a.secureCookie(r); got != tc.want {
				t.Errorf("secureCookie = %v, want %v", got, tc.want)
			}
		})
	}
}

// stringsMode — в тестах имена кейсов содержат режим; режим в cases: первое
// слово ("true"/"false"/"auto ...").
func stringsMode(name string) string {
	if len(name) >= 4 && name[:4] == "auto" {
		return config.SecureCookieAuto
	}
	return name
}
