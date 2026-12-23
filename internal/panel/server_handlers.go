package panel

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"amnezia-ui/internal/i18n"
	"amnezia-ui/internal/server"
	"amnezia-ui/internal/web"
)

// HTTP-слой настроек сервера (ТЗ §5, §5.1; контракт — docs/templates-contract.md,
// раздел «Server»). Мутации — только POST, просмотр — GET (ничего не меняет),
// всё за requireAuth (авторизация обязательна, §7.5). Секреты в ответы, логи и
// ошибки не попадают (§13): PrivateKey/HeaderProtectionKey отдаются маской.

// Формы страницы /server: у каждой своя карта Errors (контракт §5).
type serverForm int

const (
	formBasic serverForm = iota
	formAdvanced
	formHPK
	formInit
)

// serverPending — введённые, но не сохранённые значения форм после неудачного
// POST: они возвращаются в свою форму (echo, §12.1); nil — форма не
// участвовала в POST. HPK не участвует: его поля в форме нет (§13).
type serverPending struct {
	Basic    *server.Basic
	Advanced *server.Advanced
	// InitListenPort — введённый порт формы инициализации (echo после
	// неудачного POST); nil — форма не участвовала.
	InitListenPort *string
}

// handleServer — GET /server: настройки, read-only просмотр [Interface] и
// версия AWG (контракт §12; GET ничего не меняет).
func (a *App) handleServer(w http.ResponseWriter, r *http.Request) {
	data, err := a.serverData(r, nil, nil, nil, nil)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageServer, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// serverData — данные страницы /server: вид + ошибки форм после неудачного POST.
// pending — значения формы, ещё не сохранённые: ими уточняется флаг
// RestartRequired («эти значения потребуют перезапуска», ТЗ §5).
func (a *App) serverData(
	r *http.Request,
	basicErrs, advErrs, hpkErrs map[string]string,
	pending *server.Basic,
) (web.ServerData, error) {
	return a.serverDataWithInit(r, basicErrs, advErrs, hpkErrs, nil, pending)
}

// serverDataWithInit — serverData с картой ошибок формы инициализации.
func (a *App) serverDataWithInit(
	r *http.Request,
	basicErrs, advErrs, hpkErrs, initErrs map[string]string,
	pending *server.Basic,
) (web.ServerData, error) {
	ctx, cancel := context.WithTimeout(r.Context(), probeBudget)
	defer cancel()

	view, err := a.server.View(ctx)
	if err != nil {
		return web.ServerData{}, err
	}
	return buildServerDataWithInit(a.baseFor(r, web.PageServer), a.lang(r), a.awgVersion, view,
		basicErrs, advErrs, hpkErrs, initErrs, pending), nil
}

// buildServerData — маппинг домена (server.View) на модель страницы
// (контракт §12.1): действующие значения, ошибки форм, флаги, просмотр конфига.
func buildServerData(
	base web.Base,
	lang string,
	awgVersion string,
	view server.View,
	basicErrs, advErrs, hpkErrs map[string]string,
	pending *server.Basic,
) web.ServerData {
	return buildServerDataWithInit(base, lang, awgVersion, view,
		basicErrs, advErrs, hpkErrs, nil, pending)
}

// buildServerDataWithInit — buildServerData с формой инициализации:
// предзаполнение порта берётся из View.InitListenPort (только при
// !ConfigOK), Basic при этом остаётся пустым.
func buildServerDataWithInit(
	base web.Base,
	lang string,
	awgVersion string,
	view server.View,
	basicErrs, advErrs, hpkErrs, initErrs map[string]string,
	pending *server.Basic,
) web.ServerData {
	b := view.Basic
	adv := view.Advanced

	data := web.ServerData{
		Base: base,
		Basic: web.ServerBasicForm{
			ListenPort: b.ListenPort,
			Address:    b.Address,
			MTU:        b.MTU,
			DNS:        b.DNS,
			Endpoint:   b.Endpoint,
			Errors:     basicErrs,
		},
		Advanced: web.ServerAdvancedForm{
			Jc: adv.Jc, Jmin: adv.Jmin, Jmax: adv.Jmax,
			S1: adv.S1, S2: adv.S2, S3: adv.S3, S4: adv.S4,
			H1: adv.H1, H2: adv.H2, H3: adv.H3, H4: adv.H4,
			I1: adv.I1, I2: adv.I2, I3: adv.I3, I4: adv.I4, I5: adv.I5,
			ContentPaddingAddition: adv.ContentPaddingAddition,
			RekeyAfterTime:         adv.RekeyAfterTime,
			RekeyTimeout:           adv.RekeyTimeout,
			RejectAfterTime:        adv.RejectAfterTime,
			KeepaliveTimeout:       adv.KeepaliveTimeout,
			MaxHandshakeAttempts:   adv.MaxHandshakeAttempts,
			RandomTrailers:         adv.RandomTrailers,
			DisableCookies:         adv.DisableCookies,
			Errors:                 advErrs,
		},
		HPK:  web.ServerHPKForm{Errors: hpkErrs},
		Init: web.ServerInitForm{ListenPort: view.InitListenPort, Errors: initErrs},
		Interface: web.ServerInterfaceForm{
			Name:    view.InterfaceName,
			Address: serverInterfaceAddr(view),
			Port:    b.ListenPort,
		},
		RuntimeOK: view.RuntimeOK,
		// Интерфейс: подтверждённое отсутствие отдельно от сбоя опроса.
		InterfaceKnown:   view.InterfaceKnown,
		InterfacePresent: view.InterfacePresent,
		ConfigOK:         view.ConfigOK,
		// Вычисляется по снимку действующих настроек, до echo pending-значений
		// в форме после неудачного POST.
		ExportEndpointSet: strings.TrimSpace(b.Endpoint) != "",
		AWGVersion:        awgVersion,
		Config:            view.Config,
		HPKSet:            view.HPKSet,
		RestartRequired:   view.RestartRequired,
		RestartKnown:      view.RestartKnown,
	}
	if pending != nil {
		if server.RestartNeeded(view.Basic, *pending) {
			data.RestartRequired = true
			data.RestartKnown = true
		}
	}
	return data
}

// renderServer — страница с ошибками форм (echo введённых значений сохраняется:
// POST-значения попадают в форму вместо действующих).
func (a *App) renderServer(
	w http.ResponseWriter, r *http.Request,
	basicErrs, advErrs, hpkErrs map[string]string,
	pending serverPending,
) {
	a.renderServerWithInit(w, r, basicErrs, advErrs, hpkErrs, nil, pending)
}

// renderServerWithInit — renderServer с картой ошибок формы инициализации
// и echo введённого порта этой формы.
func (a *App) renderServerWithInit(
	w http.ResponseWriter, r *http.Request,
	basicErrs, advErrs, hpkErrs, initErrs map[string]string,
	pending serverPending,
) {
	data, err := a.serverDataWithInit(r, basicErrs, advErrs, hpkErrs, initErrs, pending.Basic)
	if err != nil {
		a.internalError(w, r, err)
		return
	}
	if p := pending.Basic; p != nil {
		// echo введённых значений основной формы (ввод не теряется, ТЗ §9.3).
		data.Basic.ListenPort = p.ListenPort
		data.Basic.Address = p.Address
		data.Basic.MTU = p.MTU
		data.Basic.DNS = p.DNS
		data.Basic.Endpoint = p.Endpoint
	}
	if p := pending.Advanced; p != nil {
		echoAdvanced(&data.Advanced, *p)
	}
	if p := pending.InitListenPort; p != nil {
		data.Init.ListenPort = *p
	}
	if err := a.site.RenderPage(w, http.StatusOK, web.PageServer, a.lang(r), data); err != nil {
		a.internalError(w, r, err)
	}
}

// echoAdvanced — введённые значения Advanced-формы возвращаются в модель
// страницы после неудачного POST (§12.1: ввод не теряется). HeaderProtectionKey
// сюда не переносится: поля формы нет, ввод запрещён — секрет не покидает (§13).
func echoAdvanced(dst *web.ServerAdvancedForm, in server.Advanced) {
	dst.Jc = in.Jc
	dst.Jmin = in.Jmin
	dst.Jmax = in.Jmax
	dst.S1 = in.S1
	dst.S2 = in.S2
	dst.S3 = in.S3
	dst.S4 = in.S4
	dst.H1 = in.H1
	dst.H2 = in.H2
	dst.H3 = in.H3
	dst.H4 = in.H4
	dst.I1 = in.I1
	dst.I2 = in.I2
	dst.I3 = in.I3
	dst.I4 = in.I4
	dst.I5 = in.I5
	dst.ContentPaddingAddition = in.ContentPaddingAddition
	dst.RekeyAfterTime = in.RekeyAfterTime
	dst.RekeyTimeout = in.RekeyTimeout
	dst.RejectAfterTime = in.RejectAfterTime
	dst.KeepaliveTimeout = in.KeepaliveTimeout
	dst.MaxHandshakeAttempts = in.MaxHandshakeAttempts
	dst.RandomTrailers = in.RandomTrailers
	dst.DisableCookies = in.DisableCookies
}

// handleServerInit — POST /server/init: первичная инициализация сервера
// кнопкой в UI (создание awg0.conf и ключей из baked-дефолтов для чистой
// Docker-установки образом). CSRF — глобальный CrossOriginProtection;
// per-form токен не используется. Успех/no-op → flash + 303; ошибки —
// 200 с Init.Errors (классы §11.2, см. serverInitErrorMap).
func (a *App) handleServerInit(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	port := r.PostForm.Get("listen_port")

	res, err := a.server.Initialize(r.Context(), port)
	if err != nil {
		a.serverMutationError(w, r, formInit, err, serverPending{InitListenPort: &port})
		return
	}
	msg := "flash.server_initialized"
	switch res {
	case server.InitAlreadyInitialized:
		msg = "flash.server_initialized_already"
	case server.InitInterfaceUp:
		msg = "flash.server_initialized_interface_up"
	}
	a.setFlash(r, "success", tText(lang, msg))
	http.Redirect(w, r, "/server", http.StatusSeeOther)
}

// handleServerBasic — POST /server/basic: UDP-порт, subnet, MTU, DNS, endpoint.
// Классы ошибок — §11.2: валидационные → 200 с Errors формы, известные
// операционные → 200 с _form, неожиданные → 500.
func (a *App) handleServerBasic(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	in := server.BasicInput{
		Basic: server.Basic{
			ListenPort: r.PostForm.Get("listen_port"),
			Address:    r.PostForm.Get("address"),
			MTU:        r.PostForm.Get("mtu"),
			DNS:        r.PostForm.Get("dns"),
			Endpoint:   r.PostForm.Get("endpoint"),
		},
		RestartAck: r.PostForm.Get("restart_ack") == "1",
	}
	target := in.Basic

	res, err := a.server.ApplyBasic(r.Context(), in)
	if err != nil {
		a.serverMutationError(w, r, formBasic, err, serverPending{Basic: &target})
		return
	}
	msg := "flash.server_applied"
	if res.Restarted {
		msg = "flash.server_restarted"
	}
	a.setFlash(r, "success", tText(lang, msg))
	http.Redirect(w, r, "/server", http.StatusSeeOther)
}

// handleServerAdvanced — POST /server/advanced: параметры AWG 3.x. Применяются
// живьём через syncconf (класс (а)), перезапуск не требуется.
func (a *App) handleServerAdvanced(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	in := server.AdvancedInput{CompatibilityAck: r.PostForm.Get("compatibility_ack") == "1", Advanced: server.Advanced{
		Jc:                     r.PostForm.Get("Jc"),
		Jmin:                   r.PostForm.Get("Jmin"),
		Jmax:                   r.PostForm.Get("Jmax"),
		S1:                     r.PostForm.Get("S1"),
		S2:                     r.PostForm.Get("S2"),
		S3:                     r.PostForm.Get("S3"),
		S4:                     r.PostForm.Get("S4"),
		H1:                     r.PostForm.Get("H1"),
		H2:                     r.PostForm.Get("H2"),
		H3:                     r.PostForm.Get("H3"),
		H4:                     r.PostForm.Get("H4"),
		I1:                     r.PostForm.Get("I1"),
		I2:                     r.PostForm.Get("I2"),
		I3:                     r.PostForm.Get("I3"),
		I4:                     r.PostForm.Get("I4"),
		I5:                     r.PostForm.Get("I5"),
		ContentPaddingAddition: r.PostForm.Get("ContentPaddingAddition"),
		RekeyAfterTime:         r.PostForm.Get("RekeyAfterTime"),
		RekeyTimeout:           r.PostForm.Get("RekeyTimeout"),
		RejectAfterTime:        r.PostForm.Get("RejectAfterTime"),
		KeepaliveTimeout:       r.PostForm.Get("KeepaliveTimeout"),
		MaxHandshakeAttempts:   r.PostForm.Get("MaxHandshakeAttempts"),
		RandomTrailers:         r.PostForm.Get("RandomTrailers"),
		DisableCookies:         r.PostForm.Get("DisableCookies"),
	}}

	if _, err := a.server.ApplyAdvanced(r.Context(), in); err != nil {
		a.serverMutationError(w, r, formAdvanced, err, serverPending{Advanced: &in.Advanced})
		return
	}
	a.setFlash(r, "success", tText(lang, "flash.server_applied"))
	http.Redirect(w, r, "/server", http.StatusSeeOther)
}

// handleServerHPK — POST /server/hpk: регенерация HeaderProtectionKey только с
// явным подтверждением формы (confirm=regenerate). После регенерации все ранее
// выданные клиентские .conf/QR/ссылки устаревают — клиенты обязаны переполучить
// конфиги (контракт §12, §16.9).
func (a *App) handleServerHPK(w http.ResponseWriter, r *http.Request) {
	lang := a.lang(r)
	_ = r.ParseForm()
	confirmed := r.PostForm.Get("confirm") == "regenerate"

	if _, err := a.server.RegenerateHPK(r.Context(), confirmed); err != nil {
		a.serverMutationError(w, r, formHPK, err, serverPending{})
		return
	}
	a.setFlash(r, "warning", tText(lang, "flash.hpk_regenerated"))
	http.Redirect(w, r, "/server", http.StatusSeeOther)
}

// serverInterfaceAddr — факт адреса для карточки состояния: у присутствующего
// интерфейса только живой адрес из успешного опроса (пусто — адрес неизвестен,
// конфиг его не подменяет); у отсутствующего/неизвестного — действующий адрес
// конфига, пока конфиг есть. Пусто: шаблон факт не рендерит.
func serverInterfaceAddr(view server.View) string {
	if view.InterfacePresent {
		return view.InterfaceAddr
	}
	if view.ConfigOK {
		return view.Basic.Address
	}
	return ""
}

// handleServerInterfaceStop/Start — POST /server/interface/stop|start:
// остановка и запуск awg0 из карточки состояния сервера. Действие идёт через
// server.Service.SetInterface под общим confMu (тем же, что у перезапуска и
// записи конфига): второй механизм блокировки не заводится. Успех — flash +
// 303 на /server; отказ остаётся видимым в карточке (200).
func (a *App) handleServerInterfaceStop(w http.ResponseWriter, r *http.Request) {
	a.handleServerInterface(w, r, server.InterfaceStop)
}

func (a *App) handleServerInterfaceStart(w http.ResponseWriter, r *http.Request) {
	a.handleServerInterface(w, r, server.InterfaceStart)
}

func (a *App) handleServerInterface(w http.ResponseWriter, r *http.Request, action server.InterfaceAction) {
	lang := a.lang(r)
	if err := a.server.SetInterface(r.Context(), action); err != nil {
		a.serverInterfaceError(w, r, err)
		return
	}
	key := "flash.server_interface_stopped"
	if action == server.InterfaceStart {
		key = "flash.server_interface_started"
	}
	a.setFlash(r, "success", tText(lang, key))
	http.Redirect(w, r, "/server", http.StatusSeeOther)
}

// serverInterfaceError — классы отказа действия над интерфейсом: неизвестное
// состояние опроса → собственное сообщение (действие не выполнено), сбой
// применения → err.apply_failed (как у прочих мутаций), неожиданное → 500.
// Ошибка рендерится в карточке состояния, а не теряется в редиректе.
func (a *App) serverInterfaceError(w http.ResponseWriter, r *http.Request, err error) {
	lang := a.lang(r)
	var msg string
	switch {
	case errors.Is(err, server.ErrInterfaceStateUnknown):
		msg = tText(lang, "err.server.interface_unknown")
	case errors.Is(err, server.ErrMutationFailed):
		msg = tText(lang, "err.apply_failed")
	default:
		a.internalError(w, r, err)
		return
	}
	data, derr := a.serverData(r, nil, nil, nil, nil)
	if derr != nil {
		a.internalError(w, r, derr)
		return
	}
	data.Interface.Errors = map[string]string{"_form": msg}
	if rerr := a.site.RenderPage(w, http.StatusOK, web.PageServer, lang, data); rerr != nil {
		a.internalError(w, r, rerr)
	}
}

// serverMutationError — классы ошибок мутаций настроек (контракт §12, §11.2):
//   - валидационные (ValidationErrors) → 200 с Errors формы-источника;
//   - ErrNoConfig → _form основной формы (окружение, не ошибка запроса);
//   - ErrHPKConfirm → _form формы HPK;
//   - ErrMutationFailed → _form формы-источника = err.apply_failed (без деталей);
//   - environment-классы 6.1d (ErrKeygen/ErrConfFormat/ErrServerKeysMissing/
//     store.ErrRead) → _form формы-источника = своё переводимое сообщение
//     (причина точнее «применение не удалось», показывается раньше);
//   - неожиданные → 500 (детали в лог, §13).
func (a *App) serverMutationError(
	w http.ResponseWriter, r *http.Request,
	form serverForm, err error, pending serverPending,
) {
	lang := a.lang(r)

	if form == formInit {
		errs, ok := serverInitErrorMap(lang, err)
		if !ok {
			a.internalError(w, r, err)
			return
		}
		a.renderServerWithInit(w, r, nil, nil, nil, errs, pending)
		return
	}

	var verrs server.ValidationErrors
	switch {
	case errors.As(err, &verrs):
		basic, adv, hpk := translateValidation(lang, verrs, form)
		a.renderServer(w, r, basic, adv, hpk, pending)
	case errors.Is(err, server.ErrNoConfig):
		a.renderServer(w, r,
			map[string]string{"_form": tText(lang, "err.no_config")}, nil, nil, pending)
	case errors.Is(err, server.ErrHPKConfirm):
		a.renderServer(w, r, nil, nil,
			map[string]string{"_form": tText(lang, "err.hpk_confirm")}, pending)
	default:
		key := envErrorKey(err)
		if key == "" && errors.Is(err, server.ErrMutationFailed) {
			key = "err.apply_failed"
		}
		if key == "" {
			a.internalError(w, r, err)
			return
		}
		basic, adv, hpk := map[string]string(nil), map[string]string(nil), map[string]string(nil)
		msg := map[string]string{"_form": tText(lang, key)}
		switch form {
		case formBasic:
			basic = msg
		case formAdvanced:
			adv = msg
		case formHPK:
			hpk = msg
		}
		a.renderServer(w, r, basic, adv, hpk, pending)
	}
}

// serverInitErrorMap — маппинг ошибок первичной инициализации в карту
// Init.Errors (классы §11.2): валидационные → по полям init-формы;
// ErrInitInconsistent → _form err.init_inconsistent; environment-классы
// (err.keygen/err.conf_format/…) → _form своим сообщением; прочие
// операционные сбои инициализации → _form err.init_failed. Второй
// результат false — неожиданная ошибка (500, детали только в лог, §13).
func serverInitErrorMap(lang string, err error) (map[string]string, bool) {
	var verrs server.ValidationErrors
	switch {
	case errors.As(err, &verrs):
		out := map[string]string{}
		for _, fe := range verrs {
			out[fe.Field] = i18n.T(lang, fe.Code)
		}
		if len(out) == 0 {
			out["_form"] = tText(lang, "err.init_failed")
		}
		return out, true
	case errors.Is(err, server.ErrInitInconsistent):
		return map[string]string{"_form": tText(lang, "err.init_inconsistent")}, true
	default:
		key := envErrorKey(err)
		if key == "" && (errors.Is(err, server.ErrInitFailed) ||
			errors.Is(err, server.ErrMutationFailed)) {
			key = "err.init_failed"
		}
		if key == "" {
			return nil, false
		}
		return map[string]string{"_form": tText(lang, key)}, true
	}
}

// translateValidation — коды i18n → переведённые сообщения формы-источника.
func translateValidation(lang string, verrs server.ValidationErrors, form serverForm) (
	basic, adv, hpk map[string]string) {
	out := map[string]string{}
	for _, fe := range verrs {
		out[fe.Field] = i18n.T(lang, fe.Code)
	}
	switch form {
	case formBasic:
		return out, nil, nil
	case formAdvanced:
		return nil, out, nil
	default:
		// Форма HPK полей S1–S4 не содержит: отказ пред-валидации регенерации
		// показывается в _form диалога (§5), имена полей остаются в карте.
		if _, ok := out["_form"]; !ok && len(verrs) > 0 {
			out["_form"] = i18n.T(lang, verrs[0].Code)
		}
		return nil, nil, out
	}
}
