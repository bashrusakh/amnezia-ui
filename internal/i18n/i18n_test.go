package i18n

import (
	"testing"
)

// TestKeyParity — паритет ключей ru↔en: наборы ключей обязаны совпадать
// (ТЗ §15.15: оба каталога полные, шаблоны не дублируются по языкам).
func TestKeyParity(t *testing.T) {
	for _, pair := range [][2]string{{LangRU, LangEN}, {LangEN, LangRU}} {
		from, to := pair[0], pair[1]
		for _, k := range Keys(from) {
			if !Has(to, k) {
				t.Errorf("key %q exists in %q but missing in %q", k, from, to)
			}
		}
	}
	if len(Keys(LangRU)) == 0 {
		t.Fatal("ru catalog is empty")
	}
}

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"ru": "ru", "RU": "ru", "en": "en", "EN": "en",
		"en-GB": "en", "en_US": "en", "de": "ru", "": "ru", "fr-FR": "ru",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTFallback(t *testing.T) {
	// Ключ, которого нет ни в одном каталоге → сам ключ.
	if got := T(LangEN, "no.such.key"); got != "no.such.key" {
		t.Errorf("missing key: got %q", got)
	}
	// Известный ключ: перевод на запрошенном языке.
	if got := T(LangEN, "nav.settings"); got != "Settings" {
		t.Errorf("en: got %q", got)
	}
	if got := T(LangRU, "nav.settings"); got != "Настройки" {
		t.Errorf("ru: got %q", got)
	}
	// Неизвестный язык не ломает перевод: цепочка lang → ru → en → ключ.
	if got := T("de", "nav.settings"); got != "Настройки" {
		t.Errorf("unknown lang fallback: got %q", got)
	}
	// Аргументы форматируются (Sprintf).
	if got := T(LangEN, "dash.clients_summary", 5, 2); got != "5 total · 2 active" {
		t.Errorf("args en: got %q", got)
	}
	if got := T(LangRU, "dash.clients_summary", 5, 2); got != "5 всего · 2 активных" {
		t.Errorf("args ru: got %q", got)
	}
}

func TestKeysSortedCopy(t *testing.T) {
	k := Keys(LangRU)
	if len(k) == 0 {
		t.Fatal("empty catalog")
	}
	// Снимок независим от каталога: мутация возвращённого слайса не видна в Has.
	first := k[0]
	k[0] = "mutated.by.test"
	if !Has(LangRU, first) {
		t.Fatalf("catalog key %q lost after mutating Keys() result", first)
	}
	k = Keys(LangRU)
	for i := 1; i < len(k); i++ {
		if k[i-1] >= k[i] {
			t.Fatalf("Keys not sorted: %q >= %q", k[i-1], k[i])
		}
	}
}
