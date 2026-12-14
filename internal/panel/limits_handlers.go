package panel

import (
	"errors"
	"net/http"

	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/traffic"
	"amnezia-ui/internal/web"
)

// HTTP-слой ограничений скорости и объёма (ТЗ §6, контракт §13). Мутации —
// только POST, всё за requireAuth; классы ошибок §11.2: валидация → 200 с
// картой Errors формы-источника (echo введённого), известные операционные →
// 200 с _form = err.apply_failed, неизвестный id → 404, неожиданные → 500
// (детали в лог, §13).

// whichForm — форма-источник ошибки строки (контракт §5: каждой форме своя
// карта Errors; шаблон рендерит её только в строке с совпавшим ID).
type whichForm int

const (
	formLimits whichForm = iota
	formQuota
	formRestore
)

// handleClientLimits — POST /clients/{id}/limits: поля down_mbps, up_mbps
// (пусто/0 = без лимита соответствующего направления, §6.1). Успех — 303 +
// flash.saved; применение к ядру выполняет домен (изменение без пересоздания
// клиента).
func (a *App) handleClientLimits(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	id := r.PathValue("id")
	_ = r.ParseForm()
	in := traffic.LimitsInput{
		DownMbps: r.PostForm.Get("down_mbps"),
		UpMbps:   r.PostForm.Get("up_mbps"),
	}
	if err := a.traffic.SetLimits(r.Context(), id, in); err != nil {
		a.limitsError(w, r, formLimits, id, in, traffic.QuotaInput{}, err)
		return
	}
	a.setFlash(r, "success", tText(lang, "flash.saved"))
	http.Redirect(w, r, "/clients#manage-"+id, http.StatusSeeOther)
}

// handleClientQuota — POST /clients/{id}/quota: поля quota_gb, period
// (пусто/0 GB = снять квоту, §6.2).
func (a *App) handleClientQuota(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	id := r.PathValue("id")
	_ = r.ParseForm()
	in := traffic.QuotaInput{
		LimitGB: r.PostForm.Get("quota_gb"),
		Period:  r.PostForm.Get("period"),
	}
	if err := a.traffic.SetQuota(r.Context(), id, in); err != nil {
		a.limitsError(w, r, formQuota, id, traffic.LimitsInput{}, in, err)
		return
	}
	a.setFlash(r, "success", tText(lang, "flash.saved"))
	http.Redirect(w, r, "/clients#manage-"+id, http.StatusSeeOther)
}

// handleClientQuotaRestore — POST /clients/{id}/quota/restore: ручное
// восстановление доступа после исчерпания (§6.2). Идемпотентно: без
// автоотключения — no-op 303 без события.
func (a *App) handleClientQuotaRestore(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	id := r.PathValue("id")
	if err := a.traffic.RestoreAccess(r.Context(), id); err != nil {
		a.limitsError(w, r, formRestore, id, traffic.LimitsInput{}, traffic.QuotaInput{}, err)
		return
	}
	a.setFlash(r, "success", tText(lang, "flash.client_enabled"))
	http.Redirect(w, r, "/clients#manage-"+id, http.StatusSeeOther)
}

// limitsError — единое правило классов ошибок трёх мутаций ограничений.
// echo: введённые значения возвращаются в СВОЮ форму (ТЗ §9.3).
func (a *App) limitsError(
	w http.ResponseWriter, r *http.Request,
	form whichForm, id string,
	limits traffic.LimitsInput, quota traffic.QuotaInput, err error,
) {
	lang := a.lang(r)

	var verrs traffic.FieldErrors
	switch {
	case errors.As(err, &verrs):
		errs := map[string]string{}
		for _, fe := range verrs {
			errs[fe.Field] = i18n.T(lang, fe.Code)
		}
		a.renderClientsFormError(w, r, form, id, limits, quota, errs)
	case errors.Is(err, store.ErrClientNotFound):
		a.notFound(w, r)
	case envErrorKey(err) != "":
		// environment-классы 6.1d — своя причина раньше общего err.apply_failed.
		a.renderClientsFormError(w, r, form, id, limits, quota,
			map[string]string{"_form": tText(lang, envErrorKey(err))})
	case errors.Is(err, traffic.ErrMutationFailed):
		a.renderClientsFormError(w, r, form, id, limits, quota,
			map[string]string{"_form": tText(lang, "err.apply_failed")})
	default:
		a.internalError(w, r, err)
	}
}

// renderClientsFormError — страница /clients с ошибкой формы-источника и echo
// введённых значений (контракт §5/§11: каждая строковая форма изолирована).
func (a *App) renderClientsFormError(
	w http.ResponseWriter, r *http.Request,
	form whichForm, id string,
	limits traffic.LimitsInput, quota traffic.QuotaInput, errs map[string]string,
) {
	data, err := a.clientsData(r, nil)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	// Пустой ID формы → сообщение уходит в _form создания (нет строки-источника
	// для отображения — например, невалидный id всё равно 404 выше).
	if id == "" {
		if data.Errors == nil {
			data.Errors = map[string]string{}
		}
		for k, v := range errs {
			data.Errors[k] = v
		}
	} else {
		switch form {
		case formLimits:
			data.Limits = web.LimitsForm{ID: id, DownMbps: limits.DownMbps, UpMbps: limits.UpMbps, Errors: errs}
		case formQuota:
			data.Quota = web.QuotaForm{ID: id, LimitGB: quota.LimitGB, Period: quota.Period, Errors: errs}
		case formRestore:
			data.Quota = web.QuotaForm{ID: id, Errors: errs}
		}
	}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageClients, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}
