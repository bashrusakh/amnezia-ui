// Package i18n — каталоги ключей RU/EN и перевод строк панели (ТЗ §9.3, §15.15).
//
// Правила: все вводимые пользователю строки идут через T / шаблонный {{t}};
// дубликатов шаблонов по языкам нет. Поиск ключа: запрошенный язык → ru → en →
// сам ключ (fallback зафиксирован ТЗ). Аргументы форматируются через fmt.Sprintf.
package i18n

import (
	"fmt"
	"sort"
	"strings"
)

// Поддерживаемые языки.
const (
	LangRU = "ru"
	LangEN = "en"
	// DefaultLang — язык по умолчанию: cookie отсутствует или значение неизвестно.
	DefaultLang = LangRU
)

var catalogs = map[string]map[string]string{
	LangRU: catalogRU,
	LangEN: catalogEN,
}

// Normalize приводит произвольное значение языка к поддерживаемому коду
// для <html lang>: "EN", "en-GB" → "en"; неизвестное → DefaultLang.
func Normalize(lang string) string {
	l := lang
	if i := strings.IndexAny(l, "-_"); i >= 0 {
		l = l[:i]
	}
	l = strings.ToLower(l)
	if _, ok := catalogs[l]; ok {
		return l
	}
	return DefaultLang
}

// T переводит key для языка lang; fallback: lang → ru → en → сам key.
// При наличии args значение форматируется через fmt.Sprintf.
func T(lang, key string, args ...any) string {
	msg, ok := lookup(lang, key)
	if !ok {
		return key
	}
	if len(args) > 0 {
		return fmt.Sprintf(msg, args...)
	}
	return msg
}

// TemplateFunc возвращает функцию перевода для html/template: {{t "key" args...}}.
// Язык привязывается при сборке набора шаблонов, поэтому функция не несёт
// разделяемого состояния между запросами.
func TemplateFunc(lang string) func(string, ...any) string {
	return func(key string, args ...any) string {
		return T(lang, key, args...)
	}
}

// Has сообщает, есть ли ключ в каталоге языка (без fallback) — для тестов и проверок.
func Has(lang, key string) bool {
	m, ok := catalogs[lang]
	if !ok {
		return false
	}
	_, ok = m[key]
	return ok
}

// Keys — отсортированный снимок ключей каталога языка.
func Keys(lang string) []string {
	m := catalogs[lang]
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// lookup — цепочка fallback: lang → DefaultLang (ru) → en, без повторов.
func lookup(lang, key string) (string, bool) {
	seen := make(map[string]bool, 3)
	for _, l := range []string{lang, DefaultLang, LangEN} {
		if seen[l] {
			continue
		}
		seen[l] = true
		if m, ok := catalogs[l]; ok {
			if v, ok := m[key]; ok {
				return v, true
			}
		}
	}
	return "", false
}
