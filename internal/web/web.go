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
	"dashboard-status":  "templates/fragments/dashboard-status.html",
	"monitoring-status": "templates/fragments/monitoring-status.html",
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
			t, err := parseSet(lang, "templates/partials/*.html", fragmentFiles[name])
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
		"t":             i18n.TemplateFunc(lang),
		"bytes":         humanBytes,
		"speed":         humanSpeed,
		"uptime":        humanUptime,
		"duration":      humanDuration,
		"fieldError":    fieldError,
		"gbnum":         quotaGBValue,
		"quotaPair":     quotaPair,
		"clientMB":      clientMB,
		"clientIP":      clientIP,
		"onlineCount":   onlineCountRows,
		"coarseBuckets": coarseBuckets,
		"clock":         clockTime,
		"clockHM":       clockHM,
		"clockStamp":    clockStamp,
		"clockShort":    clockShort,
		"serverZone":    serverZone,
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

// coarseBuckets — presentation-only pairwise downsample of a 50-bucket chart
// series to 25 coarse bars, mirroring Dozzle's downsampling when the dense
// grid does not fit. Missing+missing stays missing; missing+available keeps
// the available bar; two available bars take the rounded average height.
// Measured zero remains an available zero-height bar.
func coarseBuckets(buckets []ChartBucket) []ChartBucket {
	out := make([]ChartBucket, 0, (len(buckets)+1)/2)
	for i := 0; i < len(buckets); i += 2 {
		left := buckets[i]
		if i+1 == len(buckets) {
			out = append(out, left)
			continue
		}
		right := buckets[i+1]
		switch {
		case left.Available && right.Available:
			out = append(out, ChartBucket{
				Available: true,
				Height:    (left.Height + right.Height + 1) / 2,
			})
		case left.Available:
			out = append(out, left)
		case right.Available:
			out = append(out, right)
		default:
			out = append(out, ChartBucket{})
		}
	}
	return out
}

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

// humanDuration — длительность в компактном виде; секунды до минуты, затем
// минуты/часы/дни. Формат секунд совпадает с fmtDur в monitoring.js ("25 s").
func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.0f s", d.Seconds())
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

// humanUptime — uptime интерфейса/контейнера; 0 → «—» (нет данных).
// Валидный нулевой handshake идёт через humanDuration и печатает «0 s».
func humanUptime(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	return humanDuration(d)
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

// quotaPair — компактная пара "used / limit UNIT" для ячейки квоты. Единица
// выбирается от лимита в установленном диапазоне B/KB/MB/GB. Если ненулевое
// used округлилось бы до нуля, единица шагает вниз, пока лимит остаётся
// читаемым (до четырёх цифр); иначе малое значение показывается как <0.01.
// Точные байты доступны в раскрываемом представлении.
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
	for idx+1 < len(units) && limit >= uint64(units[idx+1].div) {
		idx++
	}
	for idx > 0 {
		usedText := decimal2(float64(used) / units[idx].div)
		if used == 0 || usedText != "0" {
			break
		}
		nextLimit := decimal2(float64(limit) / units[idx-1].div)
		if len(nextLimit) > 4 {
			break
		}
		idx--
	}
	usedText := decimal2(float64(used) / units[idx].div)
	if used > 0 && usedText == "0" {
		usedText = "<0.01"
	}
	return usedText + " / " +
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
