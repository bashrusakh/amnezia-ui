package panel

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/skip2/go-qrcode"

	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/web"
)

// HTTP-слой управления клиентами (ТЗ §4, контракт — docs/templates-contract.md,
// раздел «Clients»). Мутации — только POST; экспорт — GET (только чтение);
// всё за requireAuth (авторизация обязательна, §7.5). Ключи/PSK/приватные
// значения в логи, ошибки и заголовки не попадают (§13).

// qrPNGSize — размер QR-PNG (256–320 px, §4.3); ECC — Medium.
const qrPNGSize = 320

// handleClients — список клиентов + read-only статусы (GET только читает).
func (a *App) handleClients(w http.ResponseWriter, r *http.Request) {
	data, err := a.clientsData(r, nil)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageClients, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// clientsData — данные страницы /clients (список + ошибки формы после POST).
func (a *App) clientsData(r *http.Request, errs map[string]string) (web.ClientsData, error) {
	ctx, cancel := context.WithTimeout(r.Context(), probeBudget)
	defer cancel()

	listCtx := clientListContextFromRequest(r)
	res, err := a.clients.List(ctx)
	if err != nil {
		return web.ClientsData{}, err
	}
	// Лимиты скорости/квота — из store (§6): колонки и бейджи строки.
	limits, err := a.st.ListLimits()
	if err != nil {
		return web.ClientsData{}, err
	}
	limitsByID := make(map[string]store.Limits, len(limits))
	for _, l := range limits {
		limitsByID[l.ClientID] = l
	}

	rows := make([]web.ClientRow, 0, len(res.Rows))
	for _, row := range res.Rows {
		c := row.Client
		lim := limitsByID[c.ID]
		quota, _, err := a.st.GetQuota(c.ID)
		if err != nil {
			return web.ClientsData{}, err
		}
		rows = append(rows, web.ClientRow{
			ID: c.ID, Name: c.Name, Notes: c.Notes, VPNIP: c.VPNIP,
			Enabled: c.Enabled, CreatedAt: c.CreatedAt,

			PeerPresent:   row.PeerPresent,
			Online:        row.Online,
			LastHandshake: row.Status.HandshakeAgo,
			HandshakeOK:   row.Status.HandshakeOK,
			Endpoint:      row.Status.Endpoint,
			AllowedIPs:    row.Status.AllowedIPs,
			RXBytes:       row.Status.RXBytes,
			TXBytes:       row.Status.TXBytes,
			CountersOK:    row.CountersOK,

			DownMbps:      lim.DownMbps,
			UpMbps:        lim.UpMbps,
			Quota:         quotaInfo(quota),
			UploadBytes:   row.Status.RXBytes, // rx = Upload клиента (измерено)
			DownloadBytes: row.Status.TXBytes, // tx = Download клиента
		})
	}
	return web.ClientsData{
		Base:      a.baseFor(r, web.PageClients),
		Clients:   rows,
		RuntimeOK: res.RuntimeOK,
		Errors:    errs,
		Search:    listCtx.Search,
		Filter:    listCtx.Filter,
		Sort:      listCtx.Sort,
	}, nil
}

// ---------- контекст списка (поиск/фильтр/сортировка) ----------

// clientListFilters/clientListSorts mirror the roster controls
// (clients.html, clients.js): only these values are accepted from a request,
// so a mutation return cannot inject arbitrary URL state.
var clientListFilters = map[string]bool{
	"all": true, "enabled": true, "disabled": true, "online": true, "offline": true,
}
var clientListSorts = map[string]bool{
	"created-desc": true, "created-asc": true, "name-asc": true, "name-desc": true,
	"ip-asc": true, "ip-desc": true, "handshake-asc": true, "handshake-desc": true,
	"rx-desc": true, "rx-asc": true, "tx-desc": true, "tx-asc": true, "traffic-desc": true,
}

// clientListSearchMax bounds the returned search term: the roster search is a
// substring match, and the context travels in a URL.
const clientListSearchMax = 200

// clientListContext is the roster view a mutation returns to.
type clientListContext struct{ Search, Filter, Sort string }

// clientListContextFromRequest reads q/f/s from the form (POST) or query
// (GET). A malformed body yields the default context, exactly like absent
// fields: the context is presentation state and never fails a mutation.
func clientListContextFromRequest(r *http.Request) clientListContext {
	if r.Form == nil {
		_ = r.ParseForm()
	}
	c := clientListContext{
		Search: strings.TrimSpace(r.Form.Get("q")),
		Filter: r.Form.Get("f"),
		Sort:   r.Form.Get("s"),
	}
	if runes := []rune(c.Search); len(runes) > clientListSearchMax {
		c.Search = string(runes[:clientListSearchMax])
	}
	if !clientListFilters[c.Filter] {
		c.Filter = ""
	}
	if !clientListSorts[c.Sort] {
		c.Sort = ""
	}
	return c
}

// target is the /clients return URL; defaults are omitted so an operation
// without context still redirects to the plain list.
func (c clientListContext) target() string {
	v := url.Values{}
	if c.Search != "" {
		v.Set("q", c.Search)
	}
	if c.Filter != "" && c.Filter != "all" {
		v.Set("f", c.Filter)
	}
	if c.Sort != "" && c.Sort != "created-desc" {
		v.Set("s", c.Sort)
	}
	if len(v) == 0 {
		return "/clients"
	}
	return "/clients?" + v.Encode()
}

// quotaInfo — модель квоты строки (§6.2). Percent безопасен для ЛЮБОГО
// принимаемого лимита: parseQuota допускает суб-ГБ значения (e2e — 0.001 GB,
// limit ≥ 1 байт), прежнее used / (limit/100) делило на ноль при
// limit < 100 байт (panic → 500 на GET /clients, F2).
func quotaInfo(q store.Quota) web.QuotaInfo {
	info := web.QuotaInfo{
		Period:       q.Period,
		UsedBytes:    q.Used(),
		Warned:       q.Warned,
		AutoDisabled: q.AutoDisabled,
		Restored:     q.Restored,
	}
	if q.LimitBytes == 0 {
		return info // квота не задана: лимит/процент не утверждаются
	}
	info.Configured = true
	info.LimitBytes = q.LimitBytes
	if q.Used() < q.LimitBytes {
		info.RemainingBytes = q.LimitBytes - q.Used()
	}
	info.Percent = quotaPercent(q.Used(), q.LimitBytes)
	return info
}

// quotaPercent — точный floor(used×100/limit) без деления на ноль и без
// переполнения: целая часть и остаток считаются раздельно (used×100 в uint64
// переполнился бы при больших used; limit=0 → 0 — вызывается только при
// Configured). Результат может превышать 100 при исчерпании — шаблон
// ограничивает полосу (контракт §13.1).
func quotaPercent(used, limit uint64) int {
	if limit == 0 {
		return 0
	}
	return int(used/limit*100 + used%limit*100/limit)
}

// renderClients — рендер страницы с (возможными) ошибками формы создания;
// name/notes — echo введённых значений (ввод не теряется, ТЗ §9.3).
func (a *App) renderClients(w http.ResponseWriter, r *http.Request, name, notes string, errs map[string]string) {
	data, err := a.clientsData(r, errs)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	data.Name, data.Notes = name, notes
	if err := a.site.RenderPage(w, http.StatusOK, web.PageClients, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// handleClientCreate — POST /clients: создание клиента (имя, заметки).
// Успех: X-Client-Id (ссылка на новую запись для HTMX-обновления списка) +
// flash + 303 → /clients. Ошибки → 200 со страницей (Errors/_form, §11.2).
func (a *App) handleClientCreate(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	name := r.PostForm.Get("name")
	notes := r.PostForm.Get("notes")

	if errs := validateClientForm(lang, name); len(errs) > 0 {
		a.renderClients(w, r, name, notes, errs)
		return
	}

	client, err := a.clients.Create(r.Context(), clients.CreateInput{Name: name, Notes: notes})
	if err != nil {
		if errs := clientCreateFormErrors(lang, err); errs != nil {
			a.renderClients(w, r, name, notes, errs)
			return
		}
		a.internalError(w, r, err)
		return
	}
	w.Header().Set("X-Client-Id", client.ID)
	a.setFlash(r, "success", tText(lang, "flash.client_created"))
	http.Redirect(w, r, clientListContextFromRequest(r).target(), http.StatusSeeOther)
}

// handleClientMetadata — POST /clients/{id}/metadata: переименование/заметки.
// Ошибки формы рендерятся под ФОРМОЙ-ИСТОЧНИКОМ (строки клиента) с echo
// введённых значений — см. renderClientMeta (контракт §5/§11, ТЗ §9.3).
func (a *App) handleClientMetadata(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	id := r.PathValue("id")
	_ = r.ParseForm()
	name := r.PostForm.Get("name")
	notes := r.PostForm.Get("notes")

	if errs := validateClientForm(lang, name); len(errs) > 0 {
		a.renderClientMeta(w, r, id, name, notes, errs)
		return
	}
	if err := a.clients.UpdateMetadata(r.Context(), id, name, notes); err != nil {
		if errors.Is(err, store.ErrClientNotFound) || errors.Is(err, clients.ErrInvalidID) {
			a.notFound(w, r)
			return
		}
		if errs := clientFormErrors(lang, err); errs != nil {
			a.renderClientMeta(w, r, id, name, notes, errs)
			return
		}
		a.internalError(w, r, err)
		return
	}
	a.setFlash(r, "success", tText(lang, "flash.client_updated"))
	http.Redirect(w, r, "/clients#manage-"+id, http.StatusSeeOther)
}

// renderClientMeta — страница с ошибками формы метаданных: сообщения уходят в
// ClientsData.Meta (та же строка, форма-источник), введённые name/notes
// возвращаются в форму (echo). Строки с таким id нет (невалидный/неизвестный
// id) → 404, как в контракте §11.2: форма-источник неизвестна.
func (a *App) renderClientMeta(w http.ResponseWriter, r *http.Request, id, name, notes string, errs map[string]string) {
	data, err := a.clientsData(r, nil)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	found := false
	for _, row := range data.Clients {
		if row.ID == id {
			found = true
			break
		}
	}
	if !found {
		a.notFound(w, r)
		return
	}
	data.Meta = web.MetaForm{ID: id, Name: name, Notes: notes, Errors: errs}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageClients, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// handleClientSetEnabled — POST /clients/{id}/enable|disable: фактическое
// присутствие/отсутствие [Peer] в awg0.conf + syncconf (§4.1).
func (a *App) handleClientSetEnabled(enabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		lang := a.lang(r)
		id := r.PathValue("id")
		if err := a.clients.SetEnabled(r.Context(), id, enabled); err != nil {
			a.clientMutationError(w, r, id, err)
			return
		}
		msg := "flash.client_disabled"
		if enabled {
			msg = "flash.client_enabled"
		}
		a.setFlash(r, "success", tText(lang, msg))
		http.Redirect(w, r, "/clients#manage-"+id, http.StatusSeeOther)
	}
}

// handleClientDelete — POST /clients/{id}/delete.
func (a *App) handleClientDelete(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	if err := a.clients.Delete(r.Context(), r.PathValue("id")); err != nil {
		// manageID пуст: удаление не пишет контекст мутации, удалённая
		// строка никогда не сигналится (см. clientMutationError).
		a.clientMutationError(w, r, "", err)
		return
	}
	a.setFlash(r, "success", tText(lang, "flash.client_deleted"))
	http.Redirect(w, r, clientListContextFromRequest(r).target(), http.StatusSeeOther)
}

// handleClientsBulk — POST /clients/bulk: action=enable|disable|delete,
// поля id (повторяющиеся). Частичные сбои — flash с счётчиком (уровень
// success/warning/error по итогу), цикл не прерывается (сервисный слой).
func (a *App) handleClientsBulk(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	action := r.PostForm.Get("action")
	ids := r.PostForm["id"]

	res, err := a.clients.Bulk(r.Context(), action, ids)
	if err != nil {
		if errors.Is(err, clients.ErrInvalidAction) {
			a.setFlash(r, "error", tText(lang, "flash.error"))
			http.Redirect(w, r, clientListContextFromRequest(r).target(), http.StatusSeeOther)
			return
		}
		a.internalError(w, r, err)
		return
	}
	level := "success"
	switch {
	case len(res.Succeeded) == 0 && res.Requested > 0:
		level = "error"
	case len(res.Failed) > 0:
		level = "warning"
	}
	message := tText(lang, bulkFlashKey(res), len(res.Succeeded), res.Requested)
	// Единая причина «интерфейс недоступен» уже названа базовым сообщением:
	// не повторяем полное предложение у каждого клиента, только его имя.
	uniformCause := bulkIfaceCauseOnly(res)
	for i, id := range res.Failed {
		name := id
		if client, found, err := a.st.GetClient(id); err == nil && found {
			name = client.Name + " (" + id + ")"
		}
		if uniformCause {
			message += " • " + name
			continue
		}
		key := "err.apply_failed"
		if i < len(res.FailedErrs) {
			if errors.Is(res.FailedErrs[i], store.ErrClientNotFound) {
				key = "clients.bulk_not_found"
			} else if cause := envErrorKey(res.FailedErrs[i]); cause != "" {
				key = cause
			}
		}
		message += " • " + name + ": " + tText(lang, key)
	}
	a.setFlash(r, level, message)
	http.Redirect(w, r, clientListContextFromRequest(r).target(), http.StatusSeeOther)
}

// handleClientsReconcile — POST /clients/reconcile: сверка store ↔ [Peer] ↔
// `awg show` (§3.4). Пишет события → только POST (GET ничего не меняет).
func (a *App) handleClientsReconcile(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	ctx, cancel := context.WithTimeout(r.Context(), probeBudget)
	defer cancel()
	if _, err := a.clients.Reconcile(ctx); err != nil {
		if errors.Is(err, clients.ErrNoConfig) {
			a.setFlash(r, "error", tText(lang, "err.no_config"))
			http.Redirect(w, r, "/clients", http.StatusSeeOther)
			return
		}
		a.internalError(w, r, err)
		return
	}
	a.setFlash(r, "success", tText(lang, "flash.clients_reconcile"))
	http.Redirect(w, r, "/clients", http.StatusSeeOther)
}

// ---------- экспорт (GET, только чтение) ----------

// handleClientConf — GET /clients/{id}/conf: скачивание .conf
// (имя amnezia_for_awg.conf — официальное «AmneziaWG native format»).
func (a *App) handleClientConf(w http.ResponseWriter, r *http.Request) {
	file, err := a.clients.ClientConf(r.Context(), r.PathValue("id"))
	if err != nil {
		a.exportError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+file.FileName+`"`)
	noStore(w)
	_, _ = w.Write([]byte(file.Content))
}

// handleClientVPN — GET /clients/{id}/vpn: текстовая ссылка vpn:// для поля
// вставки официального Amnezia Client (метаданные container/protocol_version;
// сама ссылка — секрет, в логи не пишется).
func (a *App) handleClientVPN(w http.ResponseWriter, r *http.Request) {
	link, err := a.clients.VPNURL(r.Context(), r.PathValue("id"))
	if err != nil {
		a.exportError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	noStore(w)
	_, _ = w.Write([]byte(link))
}

// handleClientQR — GET /clients/{id}/qr: PNG QR-кода с ПОЛНЫМ ТЕКСТОМ
// клиентского .conf (wg-quick INI): QR-парсер официальных приложений Amnezia
// (extractConfigFromQr) и AmneziaWG принимает текст INI и НЕ знает префикс
// vpn:// — поэтому vpn:// остаётся отдельным текстовым экспортом для поля
// вставки. ECC Medium, 320 px (стандартная quiet-zone библиотекой).
func (a *App) handleClientQR(w http.ResponseWriter, r *http.Request) {
	file, err := a.clients.ClientConf(r.Context(), r.PathValue("id"))
	if err != nil {
		a.exportError(w, r, err)
		return
	}
	png, err := qrcode.Encode(file.Content, qrcode.Medium, qrPNGSize)
	if err != nil {
		// Ошибка ёмкости/кодирования: payload в лог не попадает.
		a.internalError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Disposition",
		`inline; filename="`+r.PathValue("id")+`.png"`)
	noStore(w)
	_, _ = w.Write(png)
}

// handleClientsZip — GET /clients/zip: ZIP всех клиентских .conf.
func (a *App) handleClientsZip(w http.ResponseWriter, r *http.Request) {
	data, err := a.clients.ZIP(r.Context())
	if err != nil {
		a.exportError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+clients.ZipFileName+`"`)
	noStore(w)
	_, _ = w.Write(data)
}

// ---------- ошибки ----------

// clientMutationError — ошибки мутаций: 404 для неизвестного id, `err.no_config`
// → flash (строка §11.2), известные операционные → 200 с _form, неожиданные →
// 500 (детали — в лог, ТЗ §13). manageID — клиент enable/disable, чей JS писал
// one-shot контекст мутации: при err.no_config редирект несёт сигнал
// ?manage=<id> для его восстановления (query, а не hash: hash-скролл уводил бы
// flash из вида; без JS параметр инертен). Пустой manageID (удаление) —
// прежний редирект без сигнала.
func (a *App) clientMutationError(w http.ResponseWriter, r *http.Request, manageID string, err error) {
	lang := a.lang(r)
	switch {
	case errors.Is(err, store.ErrClientNotFound), errors.Is(err, clients.ErrInvalidID):
		a.notFound(w, r)
	case errors.Is(err, clients.ErrNoConfig):
		a.setFlash(r, "error", tText(lang, "err.no_config"))
		target := "/clients"
		if manageID != "" {
			target = "/clients?manage=" + manageID
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	default:
		if errs := clientFormErrors(lang, err); errs != nil {
			a.renderClients(w, r, "", "", errs)
			return
		}
		a.internalError(w, r, err)
	}
}

// exportError — ошибки экспорта: 404 (нет клиента), 409 (конфиг/endpoint не
// настроены — состояние окружения, не ошибка запроса), иначе 500.
// environment-классы 6.1d (битый конфиг, отсутствующие серверные ключи, сбой
// чтения store) → 409 с переводимым сообщением: экспорт явно отказывает,
// без путей и содержимого (ТЗ §13).
func (a *App) exportError(w http.ResponseWriter, r *http.Request, err error) {
	lang := a.lang(r)
	switch {
	case errors.Is(err, store.ErrClientNotFound), errors.Is(err, clients.ErrInvalidID):
		a.notFound(w, r)
	case errors.Is(err, clients.ErrNoConfig):
		http.Error(w, tText(lang, "err.no_config"), http.StatusConflict)
	case errors.Is(err, clients.ErrEndpointUnset):
		http.Error(w, tText(lang, "err.endpoint_unset"), http.StatusConflict)
	case envErrorKey(err) != "":
		http.Error(w, tText(lang, envErrorKey(err)), http.StatusConflict)
	default:
		a.internalError(w, r, err)
	}
}

// validateClientForm — проверки формы (доменные лимиты применяет сервис и
// отдаёт их в clientFormErrors; здесь — presence для UX).
func validateClientForm(lang, name string) map[string]string {
	errs := map[string]string{}
	if strings.TrimSpace(name) == "" {
		errs["name"] = i18n.T(lang, "err.required")
	}
	return errs
}

// clientFormErrors — доменные ошибки → ключи полей переведёнными значениями
// (контракт §5); nil = неожиданная ошибка (вызывающий решает сам). Каждому
// состоянию — своё сообщение: «нет подсети» и «подсеть исчерпана» обязаны
// быть различимы для администратора (ТЗ §13), тексты не содержат деталей
// конфига (ни raw-значения Address, ни ключей). Известный операционный сбой
// применения/commit (ErrMutationFailed) → общий _form без деталей причины;
// распознанный класс причины «интерфейс недоступен» (envErrorKey) называет
// КЛАСС причины, но тоже без сырых деталей команды (ТЗ §13); специфичные
// классы (ErrNoConfig и т.п.) проверяются раньше и сохраняют свои сообщения.
func clientFormErrors(lang string, err error) map[string]string {
	t := func(key string) string { return i18n.T(lang, key) }
	switch {
	case errors.Is(err, clients.ErrInvalidName):
		return map[string]string{"name": t("err.form")}
	case errors.Is(err, clients.ErrInvalidNotes):
		return map[string]string{"notes": t("err.form")}
	case errors.Is(err, clients.ErrNoConfig):
		return map[string]string{"_form": t("err.no_config")}
	case errors.Is(err, clients.ErrNoSubnet):
		return map[string]string{"_form": t("err.no_subnet")}
	case errors.Is(err, clients.ErrSubnetExhausted):
		return map[string]string{"_form": t("err.subnet_exhausted")}
	case errors.Is(err, clients.ErrInvalidAction):
		return map[string]string{"_form": t("flash.error")}
	case envErrorKey(err) != "":
		// environment-классы 6.1d (ErrKeygen/ErrServerKeysMissing/ErrConfFormat/
		// store.ErrRead) и распознанный класс причины «интерфейс недоступен» —
		// до ErrMutationFailed: цепочка failApply может нести и класс сбоя, и
		// его причину; показывается причина (класс), без сырых деталей.
		return map[string]string{"_form": t(envErrorKey(err))}
	case errors.Is(err, clients.ErrMutationFailed):
		return map[string]string{"_form": t("err.apply_failed")}
	default:
		return nil
	}
}

// clientCreateFormErrors — ошибки формы создания: распознанный класс причины
// «интерфейс недоступен» называет исход операции по решению пользователя
// («Клиент не создан» — атомарность A7 сохранена); остальные классы — общая
// классификация clientFormErrors.
func clientCreateFormErrors(lang string, err error) map[string]string {
	if errors.Is(err, clients.ErrInterfaceUnavailable) {
		return map[string]string{"_form": i18n.T(lang, "err.apply_failed_interface_unavailable_create")}
	}
	return clientFormErrors(lang, err)
}

// bulkFlashKey — ключ flash массовой операции (контракт §11.2). По умолчанию —
// честные счётчики flash.clients_bulk; когда причины ВСЕХ сбоев принадлежат
// распознанному классу «интерфейс недоступен», сообщение называет класс
// причины и исход (та же причинная форма, что у
// err.apply_failed_interface_unavailable*), а счётчики сохраняются. При
// частичном успехе «Изменения не применены» не утверждается — ложный исход не
// заявляется. Смешанные/нераспознанные причины → прежние счётчики без имени
// причины (ложный класс не утверждается).
func bulkFlashKey(res clients.BulkResult) string {
	if !bulkIfaceCauseOnly(res) {
		return "flash.clients_bulk"
	}
	if len(res.Succeeded) > 0 {
		return "flash.clients_bulk_interface_unavailable_partial"
	}
	return "flash.clients_bulk_interface_unavailable"
}

// bulkIfaceCauseOnly — каждый сбой массовой операции несёт распознанный класс
// причины «интерфейс недоступен» (clients.ErrInterfaceUnavailable). Пустой
// набор сбоев, смешанные/нераспознанные причины и несогласованный результат →
// false (консервативно, без ложных причин в UI).
func bulkIfaceCauseOnly(res clients.BulkResult) bool {
	if len(res.Failed) == 0 || len(res.FailedErrs) != len(res.Failed) {
		return false
	}
	for _, ferr := range res.FailedErrs {
		if !errors.Is(ferr, clients.ErrInterfaceUnavailable) {
			return false
		}
	}
	return true
}
