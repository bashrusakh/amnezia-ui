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

// TestLoginSetupPostRerenderKeepsRestoreMarkers — polish: a failed
// POST /login or /setup re-render must keep the restore hint that was
// visible on GET and carry the marker in the form action (so a retry
// keeps it); without markers there is no hint and the action is plain.
func TestLoginSetupPostRerenderKeepsRestoreMarkers(t *testing.T) {
	restoredHint := i18n.T(i18n.LangRU, "login.restored_hint")
	restoreHint := i18n.T(i18n.LangRU, "login.restore_warnings_hint")
	applyHint := i18n.T(i18n.LangRU, "login.apply_failed_hint")
	check := func(t *testing.T, name, body, wantAction, wantHint string, otherHints ...string) {
		t.Helper()
		if !strings.Contains(body, `action="`+wantAction+`"`) {
			t.Errorf("%s: form action is not %q (body snippet: %.200q)", name, wantAction, body)
		}
		if wantHint != "" && !strings.Contains(body, wantHint) {
			t.Errorf("%s: re-render lost its restore hint", name)
		}
		for _, otherHint := range otherHints {
			if otherHint != "" && strings.Contains(body, otherHint) {
				t.Errorf("%s: wrong restore hint rendered", name)
			}
		}
		if wantHint == "" && (strings.Contains(body, restoredHint) || strings.Contains(body, restoreHint) || strings.Contains(body, applyHint)) {
			t.Errorf("%s: hint rendered without its marker", name)
		}
	}

	t.Run("login", func(t *testing.T) {
		e := newEnv(t)
		e.completeSetup(testUser, testPass)
		wrong := url.Values{"username": {testUser}, "password": {"WrongPassword12345"}}

		rec := e.do("POST", "/login?restore_warnings=1", wrong)
		if rec.Code != http.StatusOK {
			t.Fatalf("restore_warnings login POST = %d, want 200 re-render", rec.Code)
		}
		check(t, "login/restore_warnings", rec.Body.String(), "/login?restore_warnings=1", restoreHint, applyHint)

		rec = e.do("POST", "/login?apply_failed=1", wrong)
		if rec.Code != http.StatusOK {
			t.Fatalf("apply_failed login POST = %d, want 200 re-render", rec.Code)
		}
		check(t, "login/apply_failed", rec.Body.String(), "/login?apply_failed=1", applyHint, restoreHint)

		rec = e.do("POST", "/login", wrong)
		if rec.Code != http.StatusOK {
			t.Fatalf("plain login POST = %d, want 200 re-render", rec.Code)
		}
		check(t, "login/plain", rec.Body.String(), "/login", "", "")
	})

	// Separate env: the pair rate limit (5/min per ip‖username, setup
	// included) would otherwise trip on the fifth login POST above.
	t.Run("login-restored", func(t *testing.T) {
		e := newEnv(t)
		e.completeSetup(testUser, testPass)
		wrong := url.Values{"username": {testUser}, "password": {"WrongPassword12345"}}

		rec := e.do("POST", "/login?restored=1", wrong)
		if rec.Code != http.StatusOK {
			t.Fatalf("restored login POST = %d, want 200 re-render", rec.Code)
		}
		check(t, "login/restored", rec.Body.String(), "/login?restored=1", restoredHint, applyHint, restoreHint)

		// Precedence apply_failed > restore_warnings > restored: the
		// combined markers keep only the dominant apply_failed hint/action.
		rec = e.do("POST", "/login?restored=1&apply_failed=1", wrong)
		if rec.Code != http.StatusOK {
			t.Fatalf("restored+apply_failed login POST = %d, want 200 re-render", rec.Code)
		}
		check(t, "login/restored+apply_failed", rec.Body.String(), "/login?apply_failed=1", applyHint, restoredHint, restoreHint)
	})

	t.Run("setup", func(t *testing.T) {
		e := newEnv(t)
		// Empty token deterministically re-renders via renderErrs.
		form := url.Values{"token": {""}, "username": {testUser}, "password": {testPass}, "confirm": {testPass}}

		rec := e.do("POST", "/setup?restore_warnings=1", form)
		if rec.Code != http.StatusOK {
			t.Fatalf("restore_warnings setup POST = %d, want 200 re-render", rec.Code)
		}
		check(t, "setup/restore_warnings", rec.Body.String(), "/setup?restore_warnings=1", restoreHint, applyHint)

		rec = e.do("POST", "/setup?apply_failed=1", form)
		if rec.Code != http.StatusOK {
			t.Fatalf("apply_failed setup POST = %d, want 200 re-render", rec.Code)
		}
		check(t, "setup/apply_failed", rec.Body.String(), "/setup?apply_failed=1", applyHint, restoreHint)

		rec = e.do("POST", "/setup", form)
		if rec.Code != http.StatusOK {
			t.Fatalf("plain setup POST = %d, want 200 re-render", rec.Code)
		}
		check(t, "setup/plain", rec.Body.String(), "/setup", "", "")
	})
}
