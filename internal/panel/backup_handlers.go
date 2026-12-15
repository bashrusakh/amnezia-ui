package panel

// HTTP-слой backup/restore (ТЗ §11, Этап 6, пакет 6.1c; контракт §15).
//
//	MGET  /settings/backup  — выдача ZIP (только чтение, requireAuth)
//	MPOST /settings/restore — восстановление (деструктивное, requireAuth,
//	                          обязательный confirm, multipart/form-data)
//
// Выбор multipart (а не raw-body): восстановление — форма на /settings, и
// браузер должен отправлять файл и confirm-флаг ОДНИМ постом без JS
// (enctype=multipart/form-data, прецедент confirm=regenerate у HPK); raw-body
// потребовал бы выноса confirm в header/query и отдельного клиентского кода,
// а curl -F и <form> работают с multipart одинаково. Поля: file (ZIP) и
// confirm (=restore).
//
// Дисциплина секретов (§11, §13): состав и содержимое архива НЕ логируются
// ни на GET, ни на POST; в логи попадают только операция, результат и
// счётчики. Ошибки валидации архива показываются пользователю общим
// переводимым сообщением (err.restore_invalid) без деталей; hook-строки в
// конфиге архива (SEC-1) — отдельным различимым ключом err.restore_hooks,
// тоже без перечисления содержимого (контракт §15.3/§15.7).
//
// Порядок операции (контракт §15):
//
//  1. backup.Validate — полная валидация БЕЗ мутаций (битый/чужой архив →
//     200 с _form, состояние байт-в-байт);
//  2. под confLock: точная замена managed-набора (awg0.conf + *.key): файлы,
//     ОТСУТСТВУЮЩИЕ в архиве, удаляются СНАЧАЛА (чтобы не осталось «чужого
//     PSK»), затем backup.Restore применяет архив (файлы → store);
//  3. согласованность состояния с восстановленным store (S6-3): пересчёт кэша
//     bootstrapped от admin + EnsureBootstrapToken (без admin — новый токен,
//     штатный режим первичной настройки);
//  4. инвалидация ВСЕХ сессий (включая текущую) — подменой менеджера SCS;
//  5. применение конфига штатным протоколом: контролируемый awg-quick
//     down/up (internal/awg), затем восстановление tc-цепочки существующим
//     хуком RestoreAfterRestart (новой tc-логики нет; при отказе хука цепочку
//     доделает тик ReconcileTC);
//  6. реконсиляция peer ↔ конфиг (существующий механизм clients.Reconcile);
//  7. событие backup_restored (Detail — число клиентов);
//  8. 303 → /login?restored=1 (query-маркер без секретов: flash невозможен —
//     все сессии погашены; статичную подсказку рисует пакет 6.2 по LoginData).
//
// Отказ применения после успешного Restore (сбой down/up): состояние store и
// файлов УЖЕ новое; частичность ограничена применением конфига — событие
// backup_apply_failed (Detail — шаг), лог с деталями, 303 →
// /login?restored=1&apply_failed=1; реконсиляция в этом случае откладывается
// до успешного применения (иначе ложный дрейф), повторный restore того же
// архива идемпотентен.

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"amnezia-ui/internal/backup"
	"amnezia-ui/internal/store"
	"amnezia-ui/internal/web"
)

const (
	// backupBudget — бюджет сборки архива на GET (снапшот store + файлы).
	backupBudget = 5 * time.Second
	// restoreBudget — бюджет ФАЗЫ ПРИМЕНЕНИЯ (файлы, restart, tc, реконсиляция).
	// Сознательно не привязан к r.Context(): деструктивная операция обязана
	// довестись до конца даже при обрыве соединения клиентом.
	restoreBudget = 10 * time.Second
	// restoreMaxUpload — предел размера загружаемого архива (см.
	// err.restore_too_large); restoreMaxBody — с запасом на multipart-обвязку.
	restoreMaxUpload = 64 << 20
	restoreMaxBody   = restoreMaxUpload + (1 << 20)
	// restoreParseMemory — сколько байт multipart-формы держать в памяти
	// до временных файлов.
	restoreParseMemory = 8 << 20
)

// noStore — запрет кэширования чувствительных скачиваний (SEC-3, ТЗ §11/§13):
// архив резервной копии и клиентские экспорты (.conf, QR, vpn://, ZIP)
// содержат приватные ключи — ни браузерный кэш, ни промежуточные прокси не
// должны их хранить.
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

// handleBackupDownload — GET /settings/backup: отдача ZIP (только чтение).
// Имя файла детерминированно форматируется: amnezia-backup-<UTC RFC3339basic>.zip.
// Ошибки: нет файлов окружения (conf/ключи) → 409 err.no_config (перевод);
// прочее → 500 (детали в лог, состав архива в логи не попадает).
func (a *App) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), backupBudget)
	defer cancel()

	data, err := backup.Build(ctx, a.st, a.awgDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, tText(a.lang(r), "err.no_config"), http.StatusConflict)
			return
		}
		a.internalError(w, r, err)
		return
	}

	name := "amnezia-backup-" + time.Now().UTC().Format("20060102T150405Z") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	noStore(w)
	if _, err := w.Write(data); err != nil {
		a.log.Warn("backup response write failed",
			"component", "panel", "operation", "backup", "result", "error",
			"error", err.Error())
		return
	}
	// Только метаданные ответа: состав и содержимое архива не логируются (§13).
	a.log.Debug("backup archive served",
		"component", "panel", "operation", "backup", "result", "ok",
		"bytes", len(data))
}

// restoreErrs — карта ошибок ФОРМЫ восстановления (контракт §15): ключ всегда
// "_form" (сообщение над формой, §5), значение — уже переведённый текст по
// ключу code; детали причин в сообщения не входят (ТЗ §13).
func restoreErrs(lang, code string) map[string]string {
	return map[string]string{"_form": tText(lang, code)}
}

// restorePreflight — результат фазы до мутаций POST /settings/restore.
// Code — ключ каталога i18n отказа уровня формы или "" (фаза пройдена);
// Confirm — пройден ли обязательный гейт подтверждения (чекбокс
// confirm=restore отмечен); значение только для гейта, в повторный рендер
// формы не эхоится.
type restorePreflight struct {
	data    []byte
	man     backup.Manifest
	code    string
	confirm bool
}

// preflightRestore — фаза ДО любых мутаций: разбор multipart (с потолком
// размера), обязательный confirm, чтение файла, полная валидация архива
// (backup.Validate — read-only). Любой отказ → code без мутаций: битый/чужой
// архив оставляет store и файлы байт-в-байт (ТЗ §11, контракт §15).
func (a *App) preflightRestore(r *http.Request) restorePreflight {
	if err := r.ParseMultipartForm(restoreParseMemory); err != nil {
		code := "err.restore_no_file"
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			code = "err.restore_too_large"
		}
		return restorePreflight{code: code}
	}

	p := restorePreflight{confirm: r.PostForm.Get("confirm") == "restore"}
	if !p.confirm {
		// Деструктивная операция без подтверждения — никаких мутаций.
		p.code = "err.restore_confirm"
		return p
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		p.code = "err.restore_no_file"
		return p
	}
	defer func() { _ = file.Close() }()
	data, uploadCode := readUpload(file, restoreMaxUpload)
	if uploadCode != "" {
		p.code = uploadCode
		return p
	}
	p.data = data

	// Полная валидация БЕЗ мутаций — битый/чужой архив не должен изменить ни
	// store, ни файлы (байт-в-байт). Детали отказа — только в лог (описание
	// ошибки не содержит содержимого файлов, §13); пользователь получает общее
	// переводимое сообщение без деталей — кроме различимого класса SEC-1
	// (hook-строки): свой ключ err.restore_hooks, тоже без содержимого.
	man, err := backup.Validate(p.data, a.st)
	if err != nil {
		a.log.Warn("restore rejected: archive validation failed",
			"component", "panel", "operation", "restore", "result", "rejected",
			"error", err.Error())
		p.code = "err.restore_invalid"
		if errors.Is(err, backup.ErrHookKeys) {
			p.code = "err.restore_hooks"
		}
		return p
	}
	p.man = man
	return p
}

// handleRestorePost — POST /settings/restore: multipart (file + confirm).
// Валидационные отказы (нет файла/confirm/предел размера/битый или чужой
// архив) → 200 с _form, состояние байт-в-байт не тронуто. Успех и известный
// операционный отказ применения → 303 на /login с query-маркерами (сессии
// погашены, flash недоступен).
func (a *App) handleRestorePost(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, restoreMaxBody)

	p := a.preflightRestore(r)
	if p.code != "" {
		a.renderSettings(w, r, nil, web.RestoreForm{
			Errors: restoreErrs(a.lang(r), p.code),
		}, a.monitoringFormValues())
		return
	}
	data, man := p.data, p.man

	// Фаза 2: разрушающая часть под общим confLock (сериализация с
	// read-modify-write конфига со стороны clients/server, ТЗ §3.4).
	ctx, cancel := context.WithTimeout(context.Background(), restoreBudget)
	defer cancel()

	a.confLock.Lock()
	if err := a.dropExtraStateFiles(man); err != nil {
		a.confLock.Unlock()
		// Честный отказ до применения архива: store не тронут, часть extras
		// могла уже удалиться (остаточное окно, контракт §15); сессии живы.
		a.restoreIncomplete(w, r, err)
		return
	}
	if err := backup.Restore(data, a.st, a.awgDir); err != nil {
		a.confLock.Unlock()
		// Остаточное окно backup.Restore (файлы/store частично новые);
		// сессии ещё не погашены, retry идемпотентен (контракт §15).
		a.restoreIncomplete(w, r, err)
		return
	}

	// Согласованность кэша/токена с восстановленным store ДО погашения сессий
	// (S6-3): Replace пересоздаёт все bucket'ы, включая bootstrap, поэтому кэш
	// bootstrapped пересчитывается от admin, а при снапшоте БЕЗ admin штатно
	// выпускается новый bootstrap-токен — та же связка EnsureBootstrapToken →
	// чтение admin, что на старте (cmd/panel/main.go → panel.New). Без неё
	// гейт показывает /login, а POST /setup отвечает 500 «record missing» до
	// перезапуска. Сбой шага — честный 500 при живых сессиях, retry идемпотентен.
	if err := EnsureBootstrapToken(a.st, a.tokenPath, a.log); err != nil {
		a.confLock.Unlock()
		a.restoreIncomplete(w, r, err)
		return
	}
	adminFound, err := a.hasAdmin()
	if err != nil {
		a.confLock.Unlock()
		a.restoreIncomplete(w, r, err)
		return
	}
	a.bootstrapped.Store(adminFound)

	// Инвалидация ВСЕХ сессий, включая текущую: подмена менеджера SCS.
	// Дальше НИКАКИХ обращений к сессии этого запроса (контекст привязан к
	// старому contextKey) — поэтому успех/отказ применения отвечают 303 без
	// flash (контракт §15).
	a.invalidateAllSessions()

	// Применение конфига штатным протоколом: контролируемый awg-quick
	// down/up (internal/awg), под тем же confLock — как commit server.Service.
	restartErr := a.runtime.RestartInterface(ctx)
	a.confLock.Unlock()

	if restartErr != nil {
		// Известный операционный отказ (не 500): состояние store/файлов уже
		// новое, частичность ограничена применением конфига; детали в лог,
		// событие в журнал; реконсиляция отложена до успешного применения
		// (иначе ложный дрейф), повторный restore идемпотентен.
		a.log.Error("restore: configuration apply failed",
			"component", "panel", "operation", "restore", "result", "error",
			"error", restartErr.Error())
		a.appendEvent(store.EventBackupApplyFailed, store.SeverityError, "restart")
		http.Redirect(w, r, "/login?restored=1&apply_failed=1", http.StatusSeeOther)
		return
	}

	// Восстановление tc-цепочки существующим хуком AfterRestart (новой
	// tc-logic нет); отказ не откатывает применённое — цепочку доделает тик
	// ReconcileTC, событие tc_restore_failed пишет сам домен traffic.
	warnings := false
	if err := a.traffic.RestoreAfterRestart(ctx); err != nil {
		warnings = true
		a.log.Warn("restore: tc chain restore failed (tick will retry)",
			"component", "panel", "operation", "restore", "result", "warn",
			"error", err.Error())
	}

	// Реконсиляция peer ↔ конфиг (существующий механизм; берёт общий confMu
	// сама — ПОСЛЕ снятия нашего lock). Дрейф-события пишет она сама.
	if _, err := a.clients.Reconcile(ctx); err != nil {
		warnings = true
		a.log.Warn("restore: reconciliation failed",
			"component", "panel", "operation", "restore", "result", "warn",
			"error", err.Error())
	}

	// Событие backup_restored: Detail — языко-нейтральный параметр (число
	// клиентов восстановленного состояния).
	detail := "?"
	if clients, err := a.st.ListClients(); err == nil {
		detail = strconv.Itoa(len(clients))
	} else {
		a.log.Warn("restore: client count unavailable",
			"component", "panel", "operation", "restore", "result", "warn",
			"error", err.Error())
	}
	a.appendEvent(store.EventBackupRestored, store.SeverityInfo, detail)

	a.log.Info("restore completed",
		"component", "panel", "operation", "restore", "result", "ok",
		"clients", detail)
	// Все сессии погашены: flash невозможен → query-маркер без секретов;
	// статичную подсказку на /login рисует пакет 6.2 по LoginData (§15).
	dest := "/login?restored=1"
	if warnings {
		dest += "&restore_warnings=1"
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

// Once destructive restoration begins, an error cannot promise unchanged state.
func (a *App) restoreIncomplete(w http.ResponseWriter, r *http.Request, err error) {
	a.log.Error("restore incomplete", "component", "panel", "operation", "restore", "result", "error", "error", err.Error())
	lang := a.lang(r)
	if wantsHTML(r) {
		data := web.ErrorData{Base: web.NewBase(web.PageError, lang, a.theme(r)), Status: http.StatusInternalServerError, RestoreIncomplete: true}
		if renderErr := a.site.RenderPage(w, http.StatusInternalServerError, web.PageError, lang, data); renderErr == nil {
			return
		}
	}
	http.Error(w, tText(lang, "err.restore_incomplete"), http.StatusInternalServerError)
}

// dropExtraStateFiles — точная замена управляемого набора (контракт §15):
// из каталога состояния удаляются ТОЛЬКО файлы managed-набора (awg0.conf и
// *.key), отсутствующие в компонентах архива, — чтобы не осталось «чужого
// PSK». Прочие файлы каталога не трогаются. Вызывать после backup.Validate и
// ДО backup.Restore (валидация гарантирует, что мутации предшествуют только
// валидным архивам).
func (a *App) dropExtraStateFiles(man backup.Manifest) error {
	inArchive := make(map[string]bool, len(man.Components))
	for _, c := range man.Components {
		inArchive[c.Path] = true
	}
	// Управляемый набор: awg0.conf + все *.key каталога состояния.
	candidates := []string{backup.ConfFile}
	keys, err := filepath.Glob(filepath.Join(a.awgDir, backup.KeyGlob))
	if err != nil {
		return err
	}
	for _, p := range keys {
		candidates = append(candidates, filepath.Base(p))
	}
	for _, name := range candidates {
		if inArchive[name] {
			continue
		}
		if err := os.Remove(filepath.Join(a.awgDir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// readUpload — содержимое файловой части multipart с потолком limit байтов;
// превышение → ошибка err.restore_too_large (уже переведённый ключ вернёт
// вызывающая сторона — здесь возвращается КЛЮЧ каталога).
func readUpload(f multipart.File, limit int64) ([]byte, string) {
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, "err.restore_no_file"
	}
	if int64(len(data)) > limit {
		return nil, "err.restore_too_large"
	}
	if len(data) == 0 {
		return nil, "err.restore_no_file"
	}
	return data, ""
}

// appendEvent — событие журнала; отказ записи логируется, ответ не ломает
// (журнал не является носителем результата операции).
func (a *App) appendEvent(typ, severity, detail string) {
	if err := a.st.AppendEvent(store.Event{
		Type:     typ,
		Severity: severity,
		Detail:   detail,
	}, time.Now()); err != nil {
		a.log.Warn("event append failed",
			"component", "panel", "operation", "event", "result", "warn",
			"type", typ, "error", err.Error())
	}
}
