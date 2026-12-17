package i18n

import (
	"strings"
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

// TestRussianTerminologyDictionary (AWG-VIS-005): the Russian UI keeps one
// dictionary for user-facing action/state words instead of pairing an English
// term with its Russian translation. Standard AWG identifiers (RX/TX, Jc,
// S1-S4, H1-H4, HeaderProtectionKey, Endpoint, AWG) are deliberately kept.
func TestRussianTerminologyDictionary(t *testing.T) {
	// Case-insensitive: an all-caps "ONLINE" leftover is the same mixed term
	// as "Online". Standard AWG identifiers are checked separately below.
	for _, word := range []string{"handshake", "upload", "download", "advanced", "online"} {
		for _, k := range Keys(LangRU) {
			if v := T(LangRU, k); strings.Contains(strings.ToLower(v), word) {
				t.Errorf("ru %q still mixes English %q: %q", k, word, v)
			}
		}
	}
	// The English catalog keeps the standard terms: the Russian dictionary
	// must not be "fixed" by deleting the English vocabulary.
	for key, token := range map[string]string{
		"clients.status.online":      "Online",
		"clients.col.last_handshake": "Handshake",
		"traffic.upload":             "Upload",
		"traffic.download":           "Download",
		"server.advanced":            "Advanced",
	} {
		if v := T(LangEN, key); !strings.Contains(v, token) {
			t.Errorf("en %q = %q lost the standard term %q", key, v, token)
		}
	}
	// Client perspective: upload is the server RX direction, download is TX.
	up, down := T(LangRU, "traffic.upload"), T(LangRU, "traffic.download")
	if !strings.Contains(up, "RX") || !strings.Contains(down, "TX") {
		t.Errorf("client-relative direction lost: upload=%q download=%q", up, down)
	}
	if T(LangRU, "monitoring.legend_rx") != up || T(LangRU, "monitoring.legend_tx") != down {
		t.Error("chart legend and traffic labels must share one direction dictionary")
	}
	// Standard AWG parameter/protocol names are not translated.
	for key, token := range map[string]string{
		"awg.endpoint":       "Endpoint",
		"server.hpk.warning": "HeaderProtectionKey",
		"server.advanced":    "AWG",
		"clients.col.rx":     "RX",
		"clients.col.tx":     "TX",
	} {
		if v := T(LangRU, key); !strings.Contains(v, token) {
			t.Errorf("ru %q = %q lost the standard AWG token %q", key, v, token)
		}
	}
}
