package panel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/web"
)

// statusRecorder — фиксирует код ответа для access-лога.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// accessLog — лог запроса (ТЗ §13: component/operation/result; без query и
// cookie — в них могут попасть next/секреты).
func (a *App) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		result := "ok"
		switch {
		case status >= 500:
			result = "error"
		case status >= 400:
			result = "warn"
		}
		a.log.Log(context.Background(), levelFor(status), "http request",
			"component", "panel", "operation", "request", "result", result,
			"method", r.Method, "path", r.URL.Path, "status", status,
			"ip", a.clientIP(r))
	})
}

func levelFor(status int) slog.Level {
	switch {
	case status >= 500:
		return slog.LevelError
	case status >= 400:
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}

// recoverPanics — panic → лог + 500 без утечки стека клиенту.
func (a *App) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				a.log.Error("panic recovered",
					"component", "panel", "operation", "recover", "result", "error",
					"panic", fmt.Sprintf("%v", rec), "path", r.URL.Path)
				a.errorPage(w, r, http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// bootstrapGate — пока admin нет, все пути кроме /setup уходят на /setup.
// Исключения: /static/ (иначе страница настройки отрисуется без стилей) и
// /status (сохранение поведения Этапа 1) — интерпретация фиксируется в отчёте.
func (a *App) bootstrapGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.bootstrapped.Load() {
			next.ServeHTTP(w, r)
			return
		}
		path := r.URL.Path
		if path == "/setup" || path == "/status" || strings.HasPrefix(path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		dest := "/setup"
		if path == "/login" && r.URL.Query().Get("restored") == "1" {
			if r.URL.Query().Get("apply_failed") == "1" {
				dest += "?apply_failed=1"
			} else if r.URL.Query().Get("restore_warnings") == "1" {
				dest += "?restore_warnings=1"
			}
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
	})
}

// requireAuth — аноним → 303 /login?next=<валидный относительный путь>.
func (a *App) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.sessionUser(r) != "" {
			next.ServeHTTP(w, r)
			return
		}
		dest := "/login"
		if target := requestTarget(r); validNext(target) {
			dest += "?next=" + url.QueryEscape(target)
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
	})
}

// requestTarget — путь (+ query для GET) текущего запроса как кандидат next.
func requestTarget(r *http.Request) string {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return r.URL.RequestURI()
	}
	return r.URL.Path
}

// validNext — анти open-redirect: только абсолютные-относительные пути одного
// origin (нет схемы/хоста, нет "//", "\", управляющих символов).
func validNext(p string) bool {
	if p == "" || p[0] != '/' || strings.HasPrefix(p, "//") {
		return false
	}
	if strings.ContainsAny(p, "\\\r\n\t") {
		return false
	}
	u, err := url.Parse(p)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil {
		return false
	}
	return true
}

// localeTheme — нормализация cookie языка/темы в контекст запроса
// (mux → locale/theme → handlers).
func (a *App) localeTheme(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang, theme := i18n.DefaultLang, web.ThemeSystem
		if c, err := r.Cookie(CookieLang); err == nil {
			lang = i18n.Normalize(c.Value)
		}
		if c, err := r.Cookie(CookieTheme); err == nil {
			theme = web.NormalizeTheme(c.Value)
		}
		ctx := context.WithValue(r.Context(), ctxLang, lang)
		ctx = context.WithValue(ctx, ctxTheme, theme)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// baseFor собирает web.Base страницы: язык/тема из контекста, логин и flash
// из сессии. Сообщения flash уже переведены при установке (контракт §5).
func (a *App) baseFor(r *http.Request, page string) web.Base {
	base := web.NewBase(page, a.lang(r), a.theme(r))
	base.Username = a.sessionUser(r)
	base.Flashes = a.takeFlashes(r)
	return base
}

// notFound — 404: HTML-шаблон ошибки (контракт 2.2) при браузерном Accept,
// иначе прежний plain text для не-HTML клиентов.
func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	if !wantsHTML(r) {
		http.NotFound(w, r)
		return
	}
	a.errorPage(w, r, http.StatusNotFound)
}

// internalError — 500 без чувствительных данных в ответе; детали — в лог.
//
// Исключение (пакет 6.1d): store.ErrRead — известный операционный класс
// сбоя чтения хранилища для рендера/операций — отвечает 503 с переводимым
// сообщением err.store_read вместо голого 500; форма-получатель (POST) такие
// ошибки получает раньше, через _form (контракт §11.2).
func (a *App) internalError(w http.ResponseWriter, r *http.Request, err error) {
	a.log.Error("request failed",
		"component", "panel", "operation", r.Method+" "+r.URL.Path,
		"result", "error", "error", err.Error())
	if errors.Is(err, store.ErrRead) {
		http.Error(w, tText(a.lang(r), "err.store_read"), http.StatusServiceUnavailable)
		return
	}
	if !wantsHTML(r) {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	a.errorPage(w, r, http.StatusInternalServerError)
}

// errorPage рендерит страницу ошибки; сбой рендеринга деградирует в plain text,
// чтобы ответ с корректным кодом ушёл в любом случае.
func (a *App) errorPage(w http.ResponseWriter, r *http.Request, status int) {
	data := web.ErrorData{
		Base:   web.NewBase(web.PageError, a.lang(r), a.theme(r)),
		Status: status,
	}
	if err := a.site.RenderPage(w, status, web.PageError, a.lang(r), data); err != nil {
		a.log.Error("error page render failed",
			"component", "panel", "operation", "render_error", "result", "error",
			"error", err.Error(), "status", status)
		http.Error(w, http.StatusText(status), status)
	}
}

// wantsHTML — клиент ожидает HTML (браузер и HTMX шлют text/html в Accept);
// без явного text/html отдаётся прежний plain text.
func wantsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// serveRoutes — обёртка вокруг mux для 404-страницы: stdlib ServeMux не имеет
// NotFoundHandler, и его дефолтный 404 по пустому pattern неотличим заранее от
// 405 и редиректов (проверено: все три возвращают pattern=""). Поэтому ответы
// без pattern буферизуются: настоящий 404 при браузерном Accept рендерится как
// HTML-страница ошибки, всё остальное (405/редиректы/plain 404) отыгрывается
// байт-в-байт — семантика маршрутизации не меняется.
func (a *App) serveRoutes(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		b := &bufferedResponse{hdr: make(http.Header)}
		mux.ServeHTTP(b, r)
		if b.code == http.StatusNotFound && wantsHTML(r) {
			a.errorPage(w, r, http.StatusNotFound)
			return
		}
		b.flushTo(w)
	})
}

// bufferedResponse — минимальный буфер для ответов mux без pattern (дефолтный
// 404/405/редирект: без стриминга и потерь заголовков).
type bufferedResponse struct {
	hdr  http.Header
	code int
	body bytes.Buffer
}

func (b *bufferedResponse) Header() http.Header { return b.hdr }

func (b *bufferedResponse) WriteHeader(code int) {
	if b.code == 0 {
		b.code = code
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	if b.code == 0 {
		b.code = http.StatusOK
	}
	return b.body.Write(p)
}

func (b *bufferedResponse) flushTo(w http.ResponseWriter) {
	for k, vv := range b.hdr {
		w.Header()[k] = vv
	}
	if b.code == 0 {
		b.code = http.StatusOK
	}
	w.WriteHeader(b.code)
	_, _ = w.Write(b.body.Bytes())
}
