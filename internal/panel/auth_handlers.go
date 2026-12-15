package panel

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"time"

	"amnezia-ui/internal/auth"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/web"
)

// ---------- /setup (первичная настройка, ТЗ §7.1) ----------

// handleSetupGet — форма настройки; после завершения bootstrap маршрут отдаёт
// 404 (пакет 2.3: «после настройки /setup → 404»).
func (a *App) handleSetupGet(w http.ResponseWriter, r *http.Request) {
	if a.bootstrapped.Load() {
		a.notFound(w, r)
		return
	}
	data := web.SetupData{Base: a.baseFor(r, web.PageSetup), RestoreWarnings: r.URL.Query().Get("restore_warnings") == "1", ApplyFailed: r.URL.Query().Get("apply_failed") == "1"}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageSetup, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// handleSetupPost — цепочка (пакет 2.3): rate limit (middleware) →
// constant-time сравнение sha256(token) → валидация полей → ОДНА
// транзакция store (admin argon2id + токен used + событие) → удаление файла
// токена → ротация сессии → 303 Dashboard (авто-вход; контракт 2.2 §3).
//
// Гонка двух POST: у проигравшего либо запись уже used на момент проверки,
// либо CompleteBootstrap вернёт ErrBootstrapUsed/ErrAdminExists → 409 в обоих
// случаях (в POST нет pre-check «admin существует» → 404, поэтому 409
// детерминирован).
func (a *App) handleSetupPost(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	token := r.PostForm.Get("token")
	username := r.PostForm.Get("username")
	password := r.PostForm.Get("password")
	confirm := r.PostForm.Get("confirm")

	// Restore-маркеры приходят query-формой GET (форма переносит их в action);
	// POST-перерисовка обязана сохранить подсказку, видимую на GET.
	restoreWarnings := r.URL.Query().Get("restore_warnings") == "1"
	applyFailed := r.URL.Query().Get("apply_failed") == "1"
	renderErrs := func(errs map[string]string) {
		data := web.SetupData{
			Base:            a.baseFor(r, web.PageSetup),
			RestoreWarnings: restoreWarnings,
			ApplyFailed:     applyFailed,
			Token:           token,
			Username:        username,
			Errors:          errs,
		}
		if err := a.site.RenderPage(w, http.StatusOK, web.PageSetup, lang, data); err != nil {
			a.internalError(w, r, err)
		}
	}

	rec, found, err := a.st.GetBootstrapToken()
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if !found {
		// Записи нет (bucket bootstrap в снапшот не входит — решение §11;
		// после restore с admin активной записи не бывает) — тот же generic
		// 409 «токен использован», что и для used-токена: без утечки
		// состояния (ТЗ §13, контракт §7.1/§3), не 500.
		http.Error(w, tText(lang, "err.token_used"), http.StatusConflict)
		return
	}
	if rec.UsedAt != nil {
		// Повтор/гонка: токен уже погашен.
		http.Error(w, tText(lang, "err.token_used"), http.StatusConflict)
		return
	}

	if token == "" {
		renderErrs(map[string]string{"token": tText(lang, "err.required")})
		return
	}
	sha := TokenSHA256Hex(token)
	if subtle.ConstantTimeCompare([]byte(sha), []byte(rec.TokenSHA256)) != 1 {
		renderErrs(map[string]string{"token": tText(lang, "err.token_invalid")})
		return
	}

	if errs := validateSetup(lang, token, username, password, confirm); len(errs) > 0 {
		renderErrs(errs)
		return
	}

	hash, err := auth.Hash(password)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if err := a.st.CompleteBootstrap(username, hash, time.Now()); err != nil {
		if errors.Is(err, store.ErrBootstrapUsed) || errors.Is(err, store.ErrAdminExists) {
			http.Error(w, tText(lang, "err.token_used"), http.StatusConflict)
			return
		}
		a.internalError(w, r, err)
		return
	}
	a.bootstrapped.Store(true)

	if err := os.Remove(a.tokenPath); err != nil && !os.IsNotExist(err) {
		// Не фатально: токен погашен в store; файл подчистит следующий старт.
		a.log.Warn("bootstrap token file removal failed",
			"component", "panel", "operation", "bootstrap", "result", "error",
			"path", a.tokenPath, "error", err.Error())
	}
	if err := a.loginSession(r, username); err != nil {
		// Bootstrap уже применён; при сбое ротации (crypto/rand) пользователь
		// попадёт на /login штатным путём — фиксируем в лог без секретов.
		a.log.Error("session rotation after bootstrap failed",
			"component", "panel", "operation", "bootstrap", "result", "error",
			"error", err.Error())
	}
	a.log.Info("bootstrap completed",
		"component", "panel", "operation", "bootstrap", "result", "ok",
		"username", username)
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

// ---------- /login, /logout ----------

func (a *App) handleLoginGet(w http.ResponseWriter, r *http.Request) {
	next := r.URL.Query().Get("next")
	if a.sessionUser(r) != "" {
		dest := "/"
		if validNext(next) {
			dest = next
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}
	if validNext(next) {
		// next в action формы не переносим (там только restore-маркеры) —
		// next идёт через сессию и читается в POST.
		a.sm().Put(r.Context(), sessionNext, next)
	}
	// Маркеры после restore (контракт §15): query-параметры без секретов;
	// flash недоступен — все сессии погашены, подсказка статичная.
	data := web.LoginData{
		Base:            a.baseFor(r, web.PageLogin),
		ShowSetupHint:   !a.bootstrapped.Load(),
		Restored:        r.URL.Query().Get("restored") == "1",
		ApplyFailed:     r.URL.Query().Get("apply_failed") == "1",
		RestoreWarnings: r.URL.Query().Get("restore_warnings") == "1",
	}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageLogin, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// verifyPassword — argon2id-проверка пароля. Вынесена в переменную, чтобы тест
// считал вызовы и доказывал равную стоимость путей входа без тайминг-замеров.
var verifyPassword = auth.Verify

// handleLoginPost — авторизация. Неизвестный логин и неверный пароль дают
// ОДИНАКОВЫЙ generic-ответ (анти-enumeration: dummy-hashverify при отсутствии
// учётки, ТЗ §7.4/§7.5). Успех: ротация сессии → 303 на сохранённый next или
// "/" (контракт §3).
func (a *App) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	username := r.PostForm.Get("username")
	password := r.PostForm.Get("password")

	errs := map[string]string{}
	if username == "" {
		errs["username"] = tText(lang, "err.required")
	}
	if password == "" {
		errs["password"] = tText(lang, "err.required")
	}

	ok := false
	if len(errs) == 0 {
		admin, found, err := a.st.GetAdmin()
		if err != nil {
			a.internalError(w, r, err)
			return
		}
		if found {
			// Проверка пароля выполняется ВСЕГДА, до и независимо от
			// сопоставления логина: «нет такого логина» и «неверный пароль»
			// обязаны стоить одинаково и быть неотличимы (ТЗ §7.5,
			// анти-enumeration). Промежуточная переменная исключает
			// короткое замыкание &&, из-за которого argon2-проверка
			// пропускалась для неизвестного логина (тайминг-оракул).
			verified := verifyPassword(password, admin.PasswordHash)
			sameUser := subtle.ConstantTimeCompare([]byte(username), []byte(admin.Username)) == 1
			ok = sameUser && verified
		} else {
			// Gate не пускает сюда без admin; путь сохранён для полноты
			// анти-enumeration — стоимость проверки та же.
			auth.VerifyDummy(password)
		}
	}

	if ok {
		dest := "/"
		if next := a.sm().GetString(r.Context(), sessionNext); validNext(next) {
			dest = next
		}
		if err := a.loginSession(r, username); err != nil {
			a.internalError(w, r, err)
			return
		}
		a.log.Info("login succeeded",
			"component", "panel", "operation", "login", "result", "ok",
			"username", username)
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}

	if len(errs) == 0 {
		errs["_form"] = tText(lang, "err.credentials")
		a.log.Warn("login denied",
			"component", "panel", "operation", "login", "result", "denied",
			"username", username, "ip", a.clientIP(r))
	}
	data := web.LoginData{
		Base:            a.baseFor(r, web.PageLogin),
		Username:        username,
		ShowSetupHint:   !a.bootstrapped.Load(),
		Restored:        r.URL.Query().Get("restored") == "1",
		ApplyFailed:     r.URL.Query().Get("apply_failed") == "1",
		RestoreWarnings: r.URL.Query().Get("restore_warnings") == "1",
		Errors:          errs,
	}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageLogin, lang, data); err != nil {
		a.internalError(w, r, err)
	}
}

// handleLogout — инвалидация сессии (ТЗ §7.2), 303 → /login.
func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := a.sm().Destroy(r.Context()); err != nil {
		a.internalError(w, r, err)
		return
	}
	a.log.Info("logout",
		"component", "panel", "operation", "logout", "result", "ok")
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// ---------- /settings/password (смена пароля) ----------

// handlePasswordChange — та же валидация, что при настройке, + verify текущего
// пароля + ротация своей сессии (ТЗ §7.2, пакет 2.3).
func (a *App) handlePasswordChange(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	current := r.PostForm.Get("current_password")
	next := r.PostForm.Get("new_password")
	confirm := r.PostForm.Get("confirm_password")

	admin, err := a.adminRecord(r)
	if err != nil {
		a.internalError(w, r, err)
		return
	}

	errs := validatePasswordChange(lang, admin.Username, current, next, confirm)
	if len(errs) == 0 && !auth.Verify(current, admin.PasswordHash) {
		errs["current_password"] = tText(lang, "err.current_password")
	}
	if len(errs) > 0 {
		a.renderSettings(w, r, errs, web.RestoreForm{}, a.monitoringFormValues())
		return
	}

	hash, err := auth.Hash(next)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if err := a.st.UpdateAdminPassword(admin.Username, hash, time.Now()); err != nil {
		a.internalError(w, r, err)
		return
	}
	if err := a.loginSession(r, admin.Username); err != nil {
		a.internalError(w, r, err)
		return
	}
	a.log.Info("password changed",
		"component", "panel", "operation", "password_change", "result", "ok",
		"username", admin.Username)
	a.setFlash(r, "success", tText(lang, "flash.password_changed"))
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}
