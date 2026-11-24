package panel

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// clientIP — клиентский адрес для rate limiting и Secure-решений.
// X-Forwarded-For учитывается ТОЛЬКО когда RemoteAddr входит в
// TRUSTED_PROXY_CIDRS; разбор справа-налева: первый недоверенный адрес —
// клиент. LimitByRealIP не используется (ТЗ §7.4).
func (a *App) clientIP(r *http.Request) string {
	remote := hostOnly(r.RemoteAddr)
	if len(a.cfg.TrustedProxyCIDRs) == 0 || remote == "" || !a.ipTrusted(remote) {
		return remote
	}

	var hops []string
	for _, header := range r.Header.Values("X-Forwarded-For") {
		for _, part := range strings.Split(header, ",") {
			if p := strings.TrimSpace(part); p != "" {
				hops = append(hops, p)
			}
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		if addr, err := netip.ParseAddr(hops[i]); err != nil || !a.ipTrusted(addr.String()) {
			// Недоверенный (или не-IP мусор) — это клиент; подделанный слева
			// XFF не помогает, потому что цепочка обрывается на первом
			// недоверенном адресе справа.
			return hops[i]
		}
	}
	if len(hops) > 0 {
		return hops[0] // все прокси доверенные — клиент за крайним слева
	}
	return remote
}

// remoteTrusted — исходное соединение пришло от настроенного прокси.
func (a *App) remoteTrusted(r *http.Request) bool {
	remote := hostOnly(r.RemoteAddr)
	return remote != "" && a.ipTrusted(remote)
}

func (a *App) ipTrusted(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, p := range a.cfg.TrustedProxyCIDRs {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// hostOnly — host из "host:port" (включая bare IPv6 без скобок/порта).
func hostOnly(remote string) string {
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	return strings.Trim(remote, "[]")
}
