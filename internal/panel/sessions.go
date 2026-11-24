package panel

import (
	"encoding/json"
	"net/http"
	"time"

	"amnezia-ui/internal/config"
	"amnezia-ui/internal/web"

	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
)

// Имена cookie (контракт §6) и ключи сессии.
const (
	CookieTheme = "theme" // не HttpOnly: пишет panel.js
	CookieLang  = "lang"  // пишет только сервер

	sessionUser  = "user"  // логин администратора (нет значения = не авторизован)
	sessionNext  = "next"  // сохранённый ?next= с /login
	sessionFlash = "flash" // JSON []web.Flash (gob требует зарегистрированные
	// типы для interface-значений, поэтому строки)

	prefMaxAge = 365 * 24 * time.Hour
)

// newSessionManager — SCS in-memory store (ТЗ §7.2: после рестарта процесса
// нужно войти заново). Cookie: HttpOnly, SameSite=Lax, Path=/; Secure
// вычисляется per-request (см. loadSession).
func newSessionManager(cfg config.Config) *scs.SessionManager {
	// scs.New() по умолчанию уже использует in-memory memstore (ТЗ §7.2:
	// рестарт процесса = повторный вход).
	m := scs.New()
	m.IdleTimeout = cfg.SessionIdle
	m.Lifetime = cfg.SessionLifetime
	m.Cookie.Path = "/"
	m.Cookie.HttpOnly = true
	m.Cookie.SameSite = http.SameSiteLaxMode
	m.Cookie.Secure = false // auto/true — в копии менеджера на запрос
	return m
}

// sm — текущий менеджер сессий (атомарное чтение: restore может подменить
// экземпляр, инвалидировав все сессии; контракт §15).
func (a *App) sm() *scs.SessionManager { return a.sessions.Load() }

// loadSession выполняет LoadAndSave на per-request копии менеджера с
// вычисленным Secure-флагом: поля копии не разделяются между запросами,
// поэтому гонок нет, а коммит cookie читает флаги именно копии.
func (a *App) loadSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := *a.sm()
		m.Cookie.Secure = a.secureCookie(r)
		m.LoadAndSave(next).ServeHTTP(w, r)
	})
}

// secureCookie — режим SECURE_COOKIE (контракт §6, ТЗ §7.2).
// auto: Secure при TLS; X-Forwarded-Proto: https учитывается только когда
// RemoteAddr входит в настроенные TRUSTED_PROXY_CIDRS.
func (a *App) secureCookie(r *http.Request) bool {
	switch a.cfg.SecureCookie {
	case config.SecureCookieOn:
		return true
	case config.SecureCookieOff:
		return false
	default:
		if r.TLS != nil {
			return true
		}
		return r.Header.Get("X-Forwarded-Proto") == "https" && a.remoteTrusted(r)
	}
}

// sessionUser — логин из сессии; пусто = аноним.
func (a *App) sessionUser(r *http.Request) string {
	return a.sm().GetString(r.Context(), sessionUser)
}

// loginSession авторизует текущую сессию после ротации токена.
func (a *App) loginSession(r *http.Request, username string) error {
	m := a.sm()
	if err := m.RenewToken(r.Context()); err != nil {
		return err
	}
	m.Put(r.Context(), sessionUser, username)
	m.Remove(r.Context(), sessionNext)
	m.Remove(r.Context(), sessionFlash)
	return nil
}

// setFlash кладёт flash в сессию (переживает POST→303); message уже
// переведена вызывающей стороной (контракт §5).
func (a *App) setFlash(r *http.Request, level, message string) {
	raw, err := json.Marshal([]web.Flash{{Level: level, Message: message}})
	if err != nil {
		return
	}
	a.sm().Put(r.Context(), sessionFlash, string(raw))
}

// takeFlashes извлекает и очищает flash-сообщения текущей сессии.
func (a *App) takeFlashes(r *http.Request) []web.Flash {
	raw := a.sm().Pop(r.Context(), sessionFlash)
	s, ok := raw.(string)
	if !ok || s == "" {
		return nil
	}
	var flashes []web.Flash
	if err := json.Unmarshal([]byte(s), &flashes); err != nil {
		return nil
	}
	return flashes
}

// invalidateAllSessions инвалидирует ВСЕ действующие сессии, включая текущую
// (контракт §15): публикует КОПИЮ менеджера с пустым in-memory store.
//
// Почему копия, а не новый экземпляр scs.New(): contextKey обязан совпадать —
// запросы, начатые до подмены, держат в контексте sessionData старого
// менеджера, и обращения к сессии после подмены не должны паниковать (scs
// паникует при чужом contextKey). Свежий Store делает токены старого store
// неизвестными: каждый следующий запрос анонимен → requireAuth → /login.
// Уже начатые запросы коммитят в СТАРЫЙ store (копия в их LoadAndSave),
// от которого после публикации никто не читает — их cookie мертвы тоже.
//
// Cleanup-горутина СТАРОГО store намеренно НЕ останавливается: scs пишет
// stopCleanup в своей горутине startCleanup, и StopCleanup сразу после New()
// — data race (зафиксировано -race). Цена — одна фоновая горутина на каждую
// редкую операцию инвалидации (ручной restore); она не даёт store'у утечь в
// GC, но и не пишет никуда — только тик по просроченным токенам, которых в
// отсоединённом store никто не читает.
func (a *App) invalidateAllSessions() {
	old := a.sessions.Load()
	fresh := *old
	fresh.Store = memstore.New()
	a.sessions.Store(&fresh)
}

// setPrefCookie пишет cookie темы/языка: Path=/, SameSite=Lax, Secure по
// схеме/SECURE_COOKIE; theme — не HttpOnly (пишет panel.js), lang — HttpOnly.
func (a *App) setPrefCookie(w http.ResponseWriter, r *http.Request, name, value string, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   int(prefMaxAge.Seconds()),
		Expires:  time.Now().Add(prefMaxAge),
		HttpOnly: httpOnly,
		Secure:   a.secureCookie(r),
		SameSite: http.SameSiteLaxMode,
	})
}
