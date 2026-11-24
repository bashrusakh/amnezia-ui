package panel

import (
	"regexp"
	"unicode/utf8"

	"amnezia-ui/internal/i18n"
)

// Правила учётной записи (ТЗ §7.1, пакет 2.3): логин 3–32 символа
// [a-zA-Z0-9._-] (границы зашиты в regex), пароль ≥ 12 символов, пароль ≠
// логин/токен, confirm совпадает с паролем.
const passwordMin = 12

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,32}$`)

// validateSetup — проверки формы первичной настройки. Значения ошибок уже
// переведены (контракт §5, ключи err.*).
func validateSetup(lang, token, username, password, confirm string) map[string]string {
	errs := map[string]string{}
	t := func(key string) string { return i18n.T(lang, key) }

	if token == "" {
		errs["token"] = t("err.required")
	}
	if username == "" {
		errs["username"] = t("err.required")
	} else if !usernameRe.MatchString(username) {
		// Отдельного ключа формата нет — generic-сообщение каталога.
		errs["username"] = t("err.form")
	}
	validatePassword(errs, lang, "password", password, username, token)
	if confirm == "" {
		errs["confirm"] = t("err.required")
	} else if confirm != password {
		errs["confirm"] = t("err.mismatch")
	}
	return errs
}

// validatePasswordChange — смена пароля: та же политика пароля + проверка
// текущего пароля отдельно (verify выполняет вызывающий обработчик).
func validatePasswordChange(lang, username, current, next, confirm string) map[string]string {
	errs := map[string]string{}
	t := func(key string) string { return i18n.T(lang, key) }

	if current == "" {
		errs["current_password"] = t("err.required")
	}
	if next == "" {
		errs["new_password"] = t("err.required")
	}
	validatePassword(errs, lang, "new_password", next, username, "")
	if confirm == "" {
		errs["confirm_password"] = t("err.required")
	} else if confirm != next {
		errs["confirm_password"] = t("err.mismatch")
	}
	return errs
}

// validatePassword — политика пароля: ≥12, ≠ логин, ≠ bootstrap-токен (если
// передан). Все нарушения — err.password_weak (каталог не содержит отдельного
// ключа « ≠ логин/токен»). field — ключ ошибки в Errors ("password" /
// "new_password").
func validatePassword(errs map[string]string, lang, field, password, username, token string) {
	t := func(key string) string { return i18n.T(lang, key) }
	if password == "" {
		errs[field] = t("err.required")
		return
	}
	if utf8.RuneCountInString(password) < passwordMin ||
		(username != "" && password == username) ||
		(token != "" && password == token) {
		errs[field] = t("err.password_weak")
	}
}
