package config

import (
	"strings"
	"testing"
	"time"
)

func envFrom(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := LoadFrom(envFrom(nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Addr != DefaultAddr {
		t.Errorf("Addr = %q, want %q", c.Addr, DefaultAddr)
	}
	if c.DataDir != DefaultDataDir {
		t.Errorf("DataDir = %q, want %q", c.DataDir, DefaultDataDir)
	}
	if len(c.TrustedProxyCIDRs) != 0 || len(c.TrustedOrigins) != 0 {
		t.Errorf("trust lists = %v/%v, want empty (не доверять XFF по умолчанию)",
			c.TrustedProxyCIDRs, c.TrustedOrigins)
	}
	if c.SecureCookie != SecureCookieAuto {
		t.Errorf("SecureCookie = %q, want auto", c.SecureCookie)
	}
	if c.SessionIdle != DefaultSessionIdle || c.SessionLifetime != DefaultSessionLifetime {
		t.Errorf("sessions = %s/%s", c.SessionIdle, c.SessionLifetime)
	}
}

func TestLoadFullValid(t *testing.T) {
	c, err := LoadFrom(envFrom(map[string]string{
		"PANEL_ADDR":          "0.0.0.0:9090",
		"DATA_DIR":            "/var/lib/panel/",
		"TRUSTED_PROXY_CIDRS": " 10.0.0.1 , 192.168.0.5/24 ",
		"TRUSTED_ORIGINS":     "https://panel.example.com,panel.local:8080",
		"SECURE_COOKIE":       "TRUE",
		"SESSION_IDLE":        "15m",
		"SESSION_LIFETIME":    "12h",
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Addr != "0.0.0.0:9090" {
		t.Errorf("Addr = %q", c.Addr)
	}
	if c.DataDir != "/var/lib/panel" {
		t.Errorf("DataDir = %q (clean)", c.DataDir)
	}
	if len(c.TrustedProxyCIDRs) != 2 {
		t.Fatalf("proxies = %v", c.TrustedProxyCIDRs)
	}
	if p := c.TrustedProxyCIDRs[0]; p.String() != "10.0.0.1/32" {
		t.Errorf("bare IP prefix = %s, want 10.0.0.1/32", p)
	}
	if p := c.TrustedProxyCIDRs[1]; p.String() != "192.168.0.0/24" {
		t.Errorf("prefix = %s, want masked 192.168.0.0/24", p)
	}
	if len(c.TrustedOrigins) != 2 || c.TrustedOrigins[0] != "https://panel.example.com" {
		t.Errorf("origins = %v", c.TrustedOrigins)
	}
	if c.SecureCookie != SecureCookieOn {
		t.Errorf("SecureCookie = %q", c.SecureCookie)
	}
	if c.SessionIdle != 15*time.Minute || c.SessionLifetime != 12*time.Hour {
		t.Errorf("sessions = %s/%s", c.SessionIdle, c.SessionLifetime)
	}
}

func TestLoadValidation(t *testing.T) {
	cases := []struct {
		name  string
		env   map[string]string
		errIs string // подстрока ожидаемой ошибки (имя переменной)
	}{
		{"addr without port", map[string]string{"PANEL_ADDR": "localhost"}, "PANEL_ADDR"},
		{"addr port 0", map[string]string{"PANEL_ADDR": "127.0.0.1:0"}, "PANEL_ADDR"},
		{"addr port too big", map[string]string{"PANEL_ADDR": "1.2.3.4:70000"}, "PANEL_ADDR"},
		{"addr bad host", map[string]string{"PANEL_ADDR": "ho st:8080"}, "PANEL_ADDR"},
		{"addr all interfaces ok", map[string]string{"PANEL_ADDR": ":8080"}, ""},
		{"relative data dir", map[string]string{"DATA_DIR": "relative/path"}, "DATA_DIR"},
		{"bad cidr", map[string]string{"TRUSTED_PROXY_CIDRS": "notacidr/8"}, "TRUSTED_PROXY_CIDRS"},
		{"empty cidr item", map[string]string{"TRUSTED_PROXY_CIDRS": "10.0.0.1,,10.0.0.2"}, "TRUSTED_PROXY_CIDRS"},
		{"bad origin scheme", map[string]string{"TRUSTED_ORIGINS": "ftp://panel.example.com"}, "TRUSTED_ORIGINS"},
		{"origin with path", map[string]string{"TRUSTED_ORIGINS": "https://panel.example.com/app"}, "TRUSTED_ORIGINS"},
		{"bad origin hostport", map[string]string{"TRUSTED_ORIGINS": "panel.local:99999"}, "TRUSTED_ORIGINS"},
		{"origin bare ipv6 ok", map[string]string{"TRUSTED_ORIGINS": "::1"}, ""},
		{"secure cookie bad", map[string]string{"SECURE_COOKIE": "yes"}, "SECURE_COOKIE"},
		{"idle unparsable", map[string]string{"SESSION_IDLE": "abc"}, "SESSION_IDLE"},
		{"idle negative", map[string]string{"SESSION_IDLE": "-5m"}, "SESSION_IDLE"},
		{"lifetime zero", map[string]string{"SESSION_LIFETIME": "0s"}, "SESSION_LIFETIME"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadFrom(envFrom(tc.env))
			if tc.errIs == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("want error mentioning %q, got nil", tc.errIs)
			}
			if !strings.Contains(err.Error(), tc.errIs) {
				t.Errorf("error %q does not mention %q", err, tc.errIs)
			}
		})
	}
}
