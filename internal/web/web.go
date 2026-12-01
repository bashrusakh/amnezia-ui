// Package web — presentation-слой панели: embed.FS с шаблонами и статикой,
// рендер страниц и HTMX-фрагментов, template-func (перевод и форматирование),
// раздача /static. HTTP-обработчики, сессии и авторизация — пакет 2.3
// (см. docs/templates-contract.md).
package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"amnezia-ui/internal/i18n"
)

//go:embed templates/*.html templates/partials/*.html templates/fragments/*.html static
var assets embed.FS

// Языки, для которых собираются наборы шаблонов.
var langs = []string{i18n.LangRU, i18n.LangEN}

// pageFiles — файл страницы для каждого имени страницы.
var pageFiles = map[string]string{
	PageSetup:      "templates/setup.html",
	PageLogin:      "templates/login.html",
	PageDashboard:  "templates/dashboard.html",
	PageClients:    "templates/clients.html",
	PageServer:     "templates/server.html",
	PageMonitoring: "templates/monitoring.html",
	PageSettings:   "templates/settings.html",
	PageError:      "templates/error.html",
}

// fragmentFiles — файл фрагмента (обычный HTML без base-layout) для HTMX.
var fragmentFiles = map[string]string{
	"dashboard-status": "templates/fragments/dashboard-status.html",
}

// Site — распарсенные шаблоны (страницы и фрагменты × языки) и статический хендлер.
// Создаётся один раз при старте; безопасен для параллельного рендера.
type Site struct {
	pages  map[string]map[string]*template.Template // страница → язык → шаблон
	frags  map[string]map[string]*template.Template // фрагмент → язык → шаблон
	static http.Handler
}

// New парсит все шаблоны и готовит раздачу статики. Ошибка парсинга — сигнал
// старта не запускать (шаблоны в embed неизменяемы, повторно не читаются).
func New() (*Site, error) {
	s := &Site{
		pages: make(map[string]map[string]*template.Template, len(pageFiles)),
		frags: make(map[string]map[string]*template.Template, len(fragmentFiles)),
	}
	for page := range pageFiles {
		byLang := make(map[string]*template.Template, len(langs))
		for _, lang := range langs {
			t, err := parseSet(lang, "templates/base.html", "templates/partials/*.html",
				"templates/fragments/*.html", pageFiles[page])
			if err != nil {
				return nil, fmt.Errorf("web: parse page %s (%s): %w", page, lang, err)
			}
			byLang[lang] = t
		}
		s.pages[page] = byLang
	}
	for name := range fragmentFiles {
		byLang := make(map[string]*template.Template, len(langs))
		for _, lang := range langs {
			t, err := parseSet(lang, fragmentFiles[name])
			if err != nil {
				return nil, fmt.Errorf("web: parse fragment %s (%s): %w", name, lang, err)
			}
			byLang[lang] = t
		}
		s.frags[name] = byLang
	}

	staticFS, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, fmt.Errorf("web: static fs: %w", err)
	}
	fileServer := http.FileServer(http.FS(staticFS))
	s.static = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Закрыть листинг каталогов встроенной статики.
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
		fileServer.ServeHTTP(w, r)
	})
	return s, nil
}

// parseSet собирает один набор шаблонов: base + partials + фрагменты + страница.
// Набор привязан к языку, поэтому {{t "…"}} — чистая функция без разделяемого
// состояния между запросами.
func parseSet(lang string, patterns ...string) (*template.Template, error) {
	return template.New("set").Funcs(funcs(lang)).ParseFS(assets, patterns...)
}

// funcs — template-func набора: перевод (i18n, язык привязан) и форматирование
// технических значений для контента Этапов 3–6.
func funcs(lang string) template.FuncMap {
	return template.FuncMap{
		"t":           i18n.TemplateFunc(lang),
		"bytes":       humanBytes,
		"speed":       humanSpeed,
		"uptime":      humanUptime,
		"fieldError":  fieldError,
		"gb":          humanGB,
		"gbnum":       quotaGBValue,
		"quotaPair":   quotaPair,
		"clientMB":    clientMB,
		"clientIP":    clientIP,
		"onlineCount": onlineCountRows,
	}
}

// Render выполняет страницу целиком (base-layout) в w.
func (s *Site) Render(w io.Writer, page, lang string, data any) error {
	byLang, ok := s.pages[page]
	if !ok {
		return fmt.Errorf("web: unknown page %q", page)
	}
	t := byLang[i18n.Normalize(lang)]
	return t.ExecuteTemplate(w, "base.html", data)
}

// RenderPage рендерит страницу в буфер и пишет ответ одним блоком: при ошибке
// рендера клиент не получает обрезанный HTML, а вызывающая сторона получает
// ошибку для своего 500-ответа.
func (s *Site) RenderPage(w http.ResponseWriter, status int, page, lang string, data any) error {
	var buf bytes.Buffer
	if err := s.Render(&buf, page, lang, data); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
	return nil
}

// RenderFragment выполняет именованный фрагмент (без base-layout) — ответ HTMX.
func (s *Site) RenderFragment(w io.Writer, name, lang string, data any) error {
	byLang, ok := s.frags[name]
	if !ok {
		return fmt.Errorf("web: unknown fragment %q", name)
	}
	return byLang[i18n.Normalize(lang)].ExecuteTemplate(w, name, data)
}

// Static — хендлер статики; монтируется пакетом 2.3 как
// mux.Handle("GET /static/", http.StripPrefix("/static/", site.Static())).
func (s *Site) Static() http.Handler { return s.static }

// humanBytes — объём трафика в десятичных MB/GB (GB = 10^9, как квота):
// "1.05 MB", "950 MB", "5 GB"; ненулевое < 0.01 MB → "<0.01 MB", ноль → "0 MB".
func humanBytes(n uint64) string {
	if n == 0 {
		return "0 MB"
	}
	if n < 10_000 {
		return "<0.01 MB"
	}
	if n >= 1_000_000_000 {
		return decimal2(float64(n)/1e9) + " GB"
	}
	return decimal2(float64(n)/1e6) + " MB"
}

// decimal2 formats a displayed quantity with at most two decimal places and
// trailing zeros trimmed. It is display-only: editable form values keep their
// full precision via quotaGBValue.
func decimal2(v float64) string {
	if v == 0 {
		return "0"
	}
	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	return strings.TrimRight(s, ".")
}

// humanSpeed — Mbps-only display with at most two decimal places. Zero is
// "0 Mbps"; a nonzero rate below 0.01 Mbps is "<0.01 Mbps" instead of a false
// zero or a long fraction. Data volumes remain humanBytes.
func humanSpeed(bps uint64) string {
	if bps == 0 {
		return "0 Mbps"
	}
	mbps := float64(bps) / 1e6
	if mbps < 0.01 {
		return "<0.01 Mbps"
	}
	return decimal2(mbps) + " Mbps"
}

// clientMB — traffic column display in decimal MB, with the unit carried once
// by the header: "0", "<0.01" for nonzero below 0.01 MB, otherwise <=2 decimals.
func clientMB(n uint64) string {
	if n == 0 {
		return "0"
	}
	if n < 10_000 {
		return "<0.01"
	}
	return decimal2(float64(n) / 1e6)
}

// clientIP strips the peer port from an observed AWG endpoint for display.
// net.SplitHostPort handles IPv4 host:port and bracketed IPv6 [addr]:port; a
// raw value without a port (including bare IPv6) is returned unchanged.
func clientIP(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ""
	}
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || port == "" || host == "" {
		return endpoint
	}
	return host
}

// humanUptime — длительность в читаемый uptime; 0 → «—» (нет данных).
func humanUptime(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	d = d.Round(time.Minute)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	switch {
	case h >= 24:
		return fmt.Sprintf("%dd %02dh %02dm", h/24, h%24, m)
	case h > 0:
		return fmt.Sprintf("%dh %02dm", h, m)
	default:
		return fmt.Sprintf("%dm", m)
	}
}

// humanGB — объёмы квоты в десятичных единицах (лимит GB = 10^9 байт,
// контракт §13.2): "4.2 GB", "950 MB"; малые значения — через humanBytes (MB/GB).
func humanGB(n uint64) string {
	switch {
	case n >= 1_000_000_000_000:
		return fmt.Sprintf("%.1f TB", float64(n)/1e12)
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	default:
		return humanBytes(n)
	}
}

// quotaGBValue — лимит квоты в GB для value= формы: "0", "5", "1.5"
// (обратный вид parseQuota: GB × 10^9 → строка без хвостовых нулей).
// Точность важна для редактирования: 0.001 GB (1 MB) остаётся 0.001.
func quotaGBValue(n uint64) string {
	if n == 0 {
		return "0"
	}
	return strconv.FormatFloat(float64(n)/1e9, 'f', -1, 64)
}

// quotaPair — компактная пара "used / limit UNIT" для ячейки квоты: одна
// десятичная единица на пару, выбранная по лимиту (GB ≥ 10^9, MB ≥ 10^6,
// KB ≥ 10^3, иначе B; лимит GB = 10^9 байт). Если ненулевое значение в этой
// единице округлилось бы до 0, единица шагает вниз (GB→MB→KB→B): 1 MB при
// лимите 5 GB — это "1 / 5000 MB", а не ложный "0 / 5 GB". Не более двух знаков.
func quotaPair(used, limit uint64) string {
	if used == 0 && limit == 0 {
		return "0"
	}
	units := [...]struct {
		div  float64
		name string
	}{
		{1, "B"},
		{1e3, "KB"},
		{1e6, "MB"},
		{1e9, "GB"},
	}
	idx := 0
	switch {
	case limit >= 1_000_000_000:
		idx = 3
	case limit >= 1_000_000:
		idx = 2
	case limit >= 1_000:
		idx = 1
	}
	for idx > 0 {
		usedText := decimal2(float64(used) / units[idx].div)
		limitText := decimal2(float64(limit) / units[idx].div)
		if (used == 0 || usedText != "0") && (limit == 0 || limitText != "0") {
			break
		}
		idx--
	}
	return decimal2(float64(used)/units[idx].div) + " / " +
		decimal2(float64(limit)/units[idx].div) + " " + units[idx].name
}

// onlineCountRows — число online-клиентов Monitoring (свежесть handshake ≤
// порога, §4.2); отсутствие опроса не считается здесь — gating в шаблоне.
func onlineCountRows(rows []MonitorRow) int {
	n := 0
	for _, r := range rows {
		if r.Online {
			n++
		}
	}
	return n
}

// fieldError — значение ошибки поля из map (nil-safe): {{fieldError .Errors "x"}}.
func fieldError(errors map[string]string, key string) string { return errors[key] }
