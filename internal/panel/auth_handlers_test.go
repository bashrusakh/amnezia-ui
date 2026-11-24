package panel

import (
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"amnezia-ui/internal/auth"
	"amnezia-ui/internal/i18n"
)

// TestLoginEqualCostBothFailurePaths — равная стоимость путей отказа входа без
// тайминг-замеров: счётчик вызовов доказывает, что и неизвестный логин, и
// неверный пароль проходят ровно ОДНУ argon2-проверку и отвечают одинаковым
// generic-сообщением (ТЗ §7.5, анти-enumeration). До фикса short-circuit в
// handleLoginPost пропускал auth.Verify для неизвестного логина (0 проверок) —
// тайминг-оракул, различающий «нет учётки» и «неверный пароль».
func TestLoginEqualCostBothFailurePaths(t *testing.T) {
	e := newEnv(t)
	e.completeSetup(testUser, testPass)

	// Счётчик проверок пароля: каждая неудачная попытка обязана стоить
	// один argon2-вызов независимо от известности логина.
	var calls atomic.Int64
	orig := verifyPassword
	verifyPassword = func(password, hash string) bool {
		calls.Add(1)
		return auth.Verify(password, hash)
	}
	t.Cleanup(func() { verifyPassword = orig })

	const wrong = "WrongPassword12345"

	// Неизвестный логин → ровно одна проверка пароля.
	rec := e.do("POST", "/login", url.Values{"username": {"ghostuser"}, "password": {wrong}})
	if rec.Code != http.StatusOK {
		t.Fatalf("unknown username: status = %d, want 200", rec.Code)
	}
	if n := calls.Swap(0); n != 1 {
		t.Errorf("unknown username: password verification ran %d time(s), want exactly 1 (equal-cost, ТЗ §7.5)", n)
	}
	unknownBody := rec.Body.String()

	// Известный логин + неверный пароль → ровно одна проверка пароля.
	rec = e.do("POST", "/login", url.Values{"username": {testUser}, "password": {wrong}})
	if rec.Code != http.StatusOK {
		t.Fatalf("wrong password: status = %d, want 200", rec.Code)
	}
	if n := calls.Swap(0); n != 1 {
		t.Errorf("wrong password: password verification ran %d time(s), want exactly 1 (equal-cost, ТЗ §7.5)", n)
	}

	// Ответы неотличимы: одно и то же generic-сообщение об ошибке.
	wantMsg := i18n.T(i18n.LangRU, "err.credentials")
	if !strings.Contains(unknownBody, wantMsg) {
		t.Errorf("unknown username body lacks %q", wantMsg)
	}
	if !strings.Contains(rec.Body.String(), wantMsg) {
		t.Errorf("wrong password body lacks %q", wantMsg)
	}
}
