package panel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestErrorPages — смоук контракта ошибок (2.2 §9): браузерный Accept →
// оформленная HTML-404 с корректным кодом; без text/html — прежний plain text.
func TestErrorPages(t *testing.T) {
	e := newEnv(t)
	_ = e.completeSetup(testUser, testPass) // bootstrap-gate иначе уведёт на /setup

	get := func(accept string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/definitely-missing", nil)
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		e.handler.ServeHTTP(rec, r)
		return rec
	}

	rec := get("text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("html 404: code = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("html 404: content-type = %q", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{"<!doctype html>", `data-theme=`, "error-code", ">404<", "Страница не найдена"} {
		if !strings.Contains(body, want) {
			t.Errorf("html 404: missing %q", want)
		}
	}

	rec = get("")
	if rec.Code != http.StatusNotFound || rec.Body.String() != "404 page not found\n" {
		t.Errorf("plain 404: code = %d, body = %q", rec.Code, rec.Body.String())
	}

	// Негатив: семантика mux сохранена — незарегистрированный метод → 405, не 404.
	r := httptest.NewRequest(http.MethodDelete, "/dashboard", nil)
	r.Header.Set("Accept", "text/html")
	rec = httptest.NewRecorder()
	e.handler.ServeHTTP(rec, r)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE /dashboard = %d, want 405 (mux semantics preserved)", rec.Code)
	}
}
