package panel

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"time"

	"amnezia-ui/internal/i18n"

	"github.com/go-chi/httprate"
)

// Лимиты (ТЗ §7.4): 5/мин на связку (clientIP ‖ username) для POST /login и
// /setup, 20/мин на IP мягче. httprate — самостоятельная HTTP-библиотека,
// маршрутизатор Chi не подключается.
const (
	credLimitPerWindow = 5
	ipLimitPerWindow   = 20
	limitWindow        = time.Minute
)

// rateLimit — условное применение лимитов только к мутациям входа.
// Порядок: внешний IP-лимит → ключевой лимит (ip‖username) → обработчик.
// 429: Retry-After ставит сам httprate (OnLimit), тело — generic-сообщение без
// упоминания существования учётки.
func (a *App) rateLimit(next http.Handler) http.Handler {
	limitHandler := http.HandlerFunc(a.rateLimited)
	ipMW := httprate.LimitBy(ipLimitPerWindow, limitWindow, a.ipKey,
		httprate.WithLimitHandler(limitHandler))
	credMW := httprate.LimitBy(credLimitPerWindow, limitWindow, a.credKey,
		httprate.WithLimitHandler(limitHandler))
	protected := ipMW(credMW(next))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (r.URL.Path == "/login" || r.URL.Path == "/setup") {
			protected.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ipKey — ключ по клиентскому IP (XFF только из доверенных прокси).
func (a *App) ipKey(r *http.Request) (string, error) {
	return "ip:" + httprate.CanonicalizeIP(a.clientIP(r)), nil
}

// credKey — sha256(clientIP ‖ 0x00 ‖ username). Ошибка разбора формы не
// прерывает запрос: пустой username просто получает отдельный ключ.
func (a *App) credKey(r *http.Request) (string, error) {
	_ = r.ParseForm()
	username := r.PostForm.Get("username")
	sum := sha256.Sum256([]byte(a.clientIP(r) + "\x00" + username))
	return "pair:" + hex.EncodeToString(sum[:]), nil
}

// rateLimited — 429 c generic-текстом (нет данных об учётке) и Retry-After.
func (a *App) rateLimited(w http.ResponseWriter, r *http.Request) {
	a.log.Warn("rate limit exceeded",
		"component", "panel", "operation", "rate_limit", "result", "limited",
		"method", r.Method, "path", r.URL.Path, "ip", a.clientIP(r))
	lang := i18n.DefaultLang
	if c, err := r.Cookie(CookieLang); err == nil {
		lang = i18n.Normalize(c.Value)
	}
	// Retry-After уже установлен httprate в OnLimit.
	http.Error(w, i18n.T(lang, "err.rate_limited"), http.StatusTooManyRequests)
}
