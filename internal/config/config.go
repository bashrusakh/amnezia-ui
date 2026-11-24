// Package config — env-конфигурация панели (каркас пакета 2.1): парсинг и
// валидация без фреймворков. Потребители — пакеты 2.2/2.3 (HTTP, сессии,
// trusted proxy/origins) и store (каталог данных).
package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Значения по умолчанию.
const (
	// DefaultAddr — слушать loopback: вне контейнера панель по умолчанию не
	// выходит наружу. В контейнере адрес задаётся явно (см. README/заметки
	// пакета 2.1): публикация docker -p требует слушать все интерфейсы.
	DefaultAddr = "127.0.0.1:8080"
	// DefaultDataDir — каталог данных панели внутри volume amnezia-ui-state
	// (/opt/amnezia/awg → /opt/amnezia/awg/panel/panel.db, ТЗ-план 2.1).
	DefaultDataDir = "/opt/amnezia/awg/panel"
	// DefaultSessionIdle / DefaultSessionLifetime — окно простоя и абсолютный
	// срок сессии (ТЗ §7.2, пакет 2.3: 30m / 12h; оба env-tunable).
	DefaultSessionIdle     = 30 * time.Minute
	DefaultSessionLifetime = 12 * time.Hour
)

// Режим Secure cookie (SECURE_COOKIE).
const (
	SecureCookieAuto = "auto" // Secure, если запрос пришёл по HTTPS
	SecureCookieOn   = "true"
	SecureCookieOff  = "false"
)

// Config — действующая конфигурация панели.
type Config struct {
	Addr              string         // PANEL_ADDR — host:port
	DataDir           string         // DATA_DIR — абсолютный каталог данных
	TrustedProxyCIDRs []netip.Prefix // TRUSTED_PROXY_CIDRS — откуда можно верить X-Forwarded-For
	TrustedOrigins    []string       // TRUSTED_ORIGINS — схема://host[:port] или host[:port]
	SecureCookie      string         // SECURE_COOKIE — auto | true | false
	SessionIdle       time.Duration  // SESSION_IDLE — простой сессии
	SessionLifetime   time.Duration  // SESSION_LIFETIME — абсолютный срок сессии
	// ServerEndpoint — SERVER_ENDPOINT: публичный адрес VPN-сервера
	// "host[:port]" для экспорта клиентских конфигов (.conf Endpoint и
	// vpn:// hostName, ТЗ §4.3). Пусто → экспорт недоступен: домен панели
	// и адрес VPN-сервера — разные сущности, угадывать их нельзя.
	// host:port переопределяет порт (сценарий DNAT: снаружи другой порт,
	// чем ListenPort в awg0.conf).
	ServerEndpoint string
}

// Load читает конфигурацию из окружения процесса.
func Load() (Config, error) { return LoadFrom(os.Getenv) }

// LoadFrom — то же самое из произвольного источника значений (тестируемость).
func LoadFrom(getenv func(string) string) (Config, error) {
	var c Config
	var err error

	c.Addr = getenv("PANEL_ADDR")
	if c.Addr == "" {
		c.Addr = DefaultAddr
	}
	if err = validateAddr(c.Addr); err != nil {
		return Config{}, fmt.Errorf("config: PANEL_ADDR: %w", err)
	}

	c.DataDir = getenv("DATA_DIR")
	if c.DataDir == "" {
		c.DataDir = DefaultDataDir
	}
	if !filepath.IsAbs(c.DataDir) {
		return Config{}, fmt.Errorf("config: DATA_DIR: not an absolute path: %q", c.DataDir)
	}
	c.DataDir = filepath.Clean(c.DataDir)

	if c.TrustedProxyCIDRs, err = parsePrefixList(getenv("TRUSTED_PROXY_CIDRS")); err != nil {
		return Config{}, fmt.Errorf("config: TRUSTED_PROXY_CIDRS: %w", err)
	}
	if c.TrustedOrigins, err = parseOriginList(getenv("TRUSTED_ORIGINS")); err != nil {
		return Config{}, fmt.Errorf("config: TRUSTED_ORIGINS: %w", err)
	}

	c.SecureCookie = SecureCookieAuto
	if v := getenv("SECURE_COOKIE"); v != "" {
		switch v := strings.ToLower(v); v {
		case SecureCookieAuto, SecureCookieOn, SecureCookieOff:
			c.SecureCookie = v
		default:
			return Config{}, fmt.Errorf("config: SECURE_COOKIE: want auto|true|false, got %q", v)
		}
	}

	if c.ServerEndpoint, err = ParseEndpoint(getenv("SERVER_ENDPOINT")); err != nil {
		return Config{}, fmt.Errorf("config: SERVER_ENDPOINT: %w", err)
	}

	if c.SessionIdle, err = parseDuration(getenv("SESSION_IDLE"), DefaultSessionIdle); err != nil {
		return Config{}, fmt.Errorf("config: SESSION_IDLE: %w", err)
	}
	if c.SessionLifetime, err = parseDuration(getenv("SESSION_LIFETIME"), DefaultSessionLifetime); err != nil {
		return Config{}, fmt.Errorf("config: SESSION_LIFETIME: %w", err)
	}
	return c, nil
}

func parseDuration(v string, def time.Duration) (time.Duration, error) {
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("must be positive, got %q", v)
	}
	return d, nil
}

// validateAddr — host:port; host пуст (все интерфейсы), IP или имя хоста.
func validateAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("want host:port, got %q: %w", addr, err)
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("port must be 1..65535, got %q", port)
	}
	if host == "" {
		return nil // ":8080" — все интерфейсы, допустимо явно
	}
	if !validHost(host) {
		return fmt.Errorf("invalid host %q", host)
	}
	return nil
}

// parsePrefixList — "ip | cidr", список через запятую; ip → /32 | /128.
// ParseEndpoint — публичный разбор SERVER_ENDPOINT/настройки endpoint панели:
// "host", "host:port" или одиночный IP; пусто допустимо (экспорт просто будет
// недоступен). Схема/путь запрещены — это сетевой адрес VPN, а не URL.
// Используется доменом настроек сервера (Этап 4) для валидации до применения.
func ParseEndpoint(v string) (string, error) { return parseEndpoint(v) }

// parseEndpoint — SERVER_ENDPOINT: "host", "host:port" или одиночный IP;
// пусто допустимо (экспорт просто будет недоступен). Схема/путь запрещены —
// это сетевой адрес VPN, а не URL.
func parseEndpoint(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if strings.Contains(v, "://") {
		return "", fmt.Errorf("must be host[:port], not a URL, got %q", v)
	}
	if err := validateHostPort(v); err != nil {
		return "", err
	}
	return v, nil
}

func parsePrefixList(v string) ([]netip.Prefix, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for _, item := range splitList(v) {
		p, err := parsePrefix(item)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", item, err)
		}
		out = append(out, p)
	}
	return out, nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// parseOriginList — "scheme://host[:port] | host[:port]", список через запятую.
func parseOriginList(v string) ([]string, error) {
	if strings.TrimSpace(v) == "" {
		return nil, nil
	}
	var out []string
	for _, item := range splitList(v) {
		if err := validateOrigin(item); err != nil {
			return nil, fmt.Errorf("%q: %w", item, err)
		}
		out = append(out, item)
	}
	return out, nil
}

func validateOrigin(s string) error {
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return err
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("scheme must be http or https, got %q", u.Scheme)
		}
		if u.Host == "" {
			return fmt.Errorf("empty host")
		}
		if u.User != nil {
			return fmt.Errorf("origin must not contain userinfo")
		}
		if u.Path != "" && u.Path != "/" {
			return fmt.Errorf("origin must not contain a path")
		}
		return nil
	}
	return validateHostPort(s)
}

func validateHostPort(s string) error {
	if host, port, err := net.SplitHostPort(s); err == nil {
		p, perr := strconv.Atoi(port)
		if perr != nil || p < 1 || p > 65535 {
			return fmt.Errorf("port must be 1..65535, got %q", port)
		}
		if !validHost(host) {
			return fmt.Errorf("invalid host %q", host)
		}
		return nil
	}
	// Без порта: имя хоста или одиночный IP (в т.ч. IPv6 в скобках не нужен).
	if strings.Contains(s, ":") {
		if _, err := netip.ParseAddr(s); err == nil {
			return nil
		}
		return fmt.Errorf("invalid host:port")
	}
	if !validHost(s) {
		return fmt.Errorf("invalid host %q", s)
	}
	return nil
}

// validHost — IP (v4/v6) или hostname из [A-Za-z0-9._-].
func validHost(host string) bool {
	if host == "" {
		return false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9', r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// splitList — элементы списка через запятую с обрезкой пробелов; пустые
// элементы ("a,,b", хвостовая запятая) — ошибка конфигурации.
func splitList(v string) []string {
	items := strings.Split(v, ",")
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, strings.TrimSpace(it))
	}
	return out
}
