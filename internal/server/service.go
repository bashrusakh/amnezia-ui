package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/store"
)

// Basic — основные параметры сервера (ТЗ §5).
//
// ListenPort/Address/MTU живут в [Interface] awg0.conf; DNS и Endpoint панель
// хранит сама (store, bucket settings): в серверном конфиге их НЕТ, а в
// клиентские .conf они попадают при экспорте (§11.3).
type Basic struct {
	ListenPort string
	Address    string
	MTU        string
	DNS        string // "ip1, ip2"; эффективное значение (пусто → дефолты клиента)
	Endpoint   string // "host[:port]"; эффективное значение (пусто → env не задан)
}

// Advanced — Advanced AWG 3.x (ТЗ §5.1): device-level параметры [Interface].
// HeaderProtectionKey отдельной строкой формы НЕ редактируется — только
// явная регенерация (RegenerateHPK).
type Advanced struct {
	Jc, Jmin, Jmax         string
	S1, S2, S3, S4         string
	H1, H2, H3, H4         string
	I1, I2, I3, I4, I5     string
	HeaderProtectionKey    string // read-only (маскируется при просмотре)
	ContentPaddingAddition string
	RekeyAfterTime         string
	RekeyTimeout           string
	RejectAfterTime        string
	KeepaliveTimeout       string
	MaxHandshakeAttempts   string
	RandomTrailers         string // on | off; "" — не задан
	DisableCookies         string // on | off; "" — не задан
}

// Options — зависимости сервиса.
type Options struct {
	Store   store.Store
	Runtime *awg.Runtime
	Logger  *slog.Logger
	Now     func() time.Time
	// EndpointDefault — SERVER_ENDPOINT: начальное значение настройки
	// endpoint (при отсутствии ключа store).
	EndpointDefault string
	// ConfLock — общий мьютекс записи awg0.conf с доменом клиентов
	// (internal/clients): обе стороны делают read-modify-write одного файла,
	// без общей блокировки параллельное создание клиента и применение
	// настроек потеряло бы чужие правки (ТЗ §3.4). nil → собственный.
	ConfLock sync.Locker
	// AfterRestart — hook восстановления состояния ПОСЛЕ пересоздания
	// интерфейса (ТЗ §16.7, Этап 5: tc-правила). Сейчас пустая точка:
	// nil → ничего; Этап 5 регистрирует восстановление shaping-правил.
	AfterRestart func(ctx context.Context) error
	// DefaultsPath — путь к baked-значениям подстановки deploy/awg-defaults.env
	// (в образе /opt/amnezia/awg-defaults.env, Dockerfile). Пусто →
	// DefaultDefaultsPath. Значения не дублируются константами и не embed-ятся:
	// единственный источник — этот файл в образе.
	DefaultsPath string
}

// Service — владелец применения настроек сервера (протокол A7, расширение
// пакета 4.1): запись конфига → применение (syncconf | awg-quick down/up) →
// commit store; сбой → откат/компенсация + событие.
type Service struct {
	st  store.Store
	rt  *awg.Runtime
	log *slog.Logger
	now func() time.Time

	confPath         string
	endpointDefault  string
	confMu           sync.Locker
	afterRestartHook func(ctx context.Context) error
	defaultsPath     string
}

// New собирает сервис. Ошибка — конфигурация невалидна, старт не поднимать.
func New(o Options) (*Service, error) {
	if o.Store == nil || o.Runtime == nil {
		return nil, errors.New("server: store and runtime are required")
	}
	s := &Service{
		st:               o.Store,
		rt:               o.Runtime,
		log:              o.Logger,
		now:              o.Now,
		confPath:         o.Runtime.ConfPath,
		endpointDefault:  o.EndpointDefault,
		confMu:           o.ConfLock,
		afterRestartHook: o.AfterRestart,
		defaultsPath:     o.DefaultsPath,
	}
	if s.defaultsPath == "" {
		s.defaultsPath = DefaultDefaultsPath
	}
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.confMu == nil {
		s.confMu = &sync.Mutex{}
	}
	return s, nil
}

// View — read-only данные настроек для GET /server (контракт §12).
type View struct {
	Basic    Basic
	Advanced Advanced
	// ConfigOK — awg0.conf прочитан; false → первичная инициализация не
	// выполнена (ErrNoConfig сообщается вызывающему через поле формы).
	ConfigOK bool
	// InitListenPort — предзаполнение UDP-порта формы первичной инициализации
	// из baked-дефолтов (AWG_SERVER_PORT). Заполняется ТОЛЬКО при
	// !ConfigOK; Basic при этом остаётся пустым.
	InitListenPort string
	// Config — секция [Interface] с масками "(hidden)" у PrivateKey и
	// HeaderProtectionKey (ТЗ §5 «просмотр актуальной конфигурации», §13).
	Config string
	HPKSet bool
	// RuntimeOK — опрос `ip` вернул живые значения (интерфейс присутствует);
	// без него выводы о runtime не делаются (отсутствие опроса ≠ отсутствие
	// состояния, §3.4).
	RuntimeOK bool
	// InterfaceKnown/InterfacePresent разделяют подтверждённое отсутствие
	// интерфейса и недоступный опрос: known absent → Present=false, а сбой
	// опроса → Known=false («нет опроса», не «не обнаружен»).
	InterfaceKnown   bool
	InterfacePresent bool
	// InterfaceName — имя управляемого интерфейса (awg0), известное всегда;
	// InterfaceAddr — живой IPv4-адрес из успешного опроса (пусто, когда
	// опрос не дал адреса: интерфейс отсутствует, недоступен или без IPv4).
	InterfaceName string
	InterfaceAddr string
	// RestartKnown — можно ли подтвердить отсутствие drift: конфиг, probe и
	// сравниваемые значения Address/MTU доступны.
	RestartKnown bool
	// RestartRequired — действующий конфиг и живой интерфейс разошлись по
	// параметрам класса (б) (Address/MTU): интерфейс требует перезапуска.
	// Значение вычисляется по факту опроса, а не по намерениям.
	RestartRequired bool
}

// View читает конфиг, store и состояние интерфейса. Ошибка — только сбой
// store/чтения (неожиданный класс → 500); отсутствие конфига — ConfigOK=false.
//
// Снимок согласован: confMu удерживается на чтении конфига/настроек и опроса
// интерфейса — параллельное применение (write → syncconf → commit) не может
// попасть в промежуток между этими чтениями (закрытое замечание Low-2;
// та же дисциплина, что у Reconcile, §3.4).
func (s *Service) View(ctx context.Context) (View, error) {
	s.confMu.Lock()
	defer s.confMu.Unlock()

	v := View{InterfaceName: s.rt.Iface}
	conf, params, err := s.loadConf()
	if err != nil {
		if errors.Is(err, ErrNoConfig) {
			// Предзаполнение порта инициализации — отдельным полем; Basic
			// остаётся пустым. Сбой чтения baked-дефолтов не превращает
			// страницу в 500: поле остаётся пустым, а сама инициализация
			// откажет типизированно при попытке.
			if port, derr := s.defaultListenPort(); derr != nil {
				s.log.Warn("init defaults unavailable for listen port prefill",
					"component", "server", "operation", "view", "result", "warn",
					"error", derr.Error())
			} else {
				v.InitListenPort = port
			}
			return v, nil
		}
		return View{}, err
	}
	basic, err := s.basicOf(params)
	if err != nil {
		return View{}, err
	}
	v.Basic = basic
	v.Advanced = advancedFrom(params)
	v.ConfigOK = true
	v.Config = conf.RedactedInterface()
	v.HPKSet = strings.TrimSpace(params["HeaderProtectionKey"]) != ""
	if link, lerr := s.rt.LinkState(ctx); lerr == nil {
		v.RuntimeOK = true
		v.InterfaceKnown = true
		v.InterfacePresent = true
		v.InterfaceAddr = link.Addr
		v.RestartRequired = linkDrift(basic, link)
		// MTU живого интерфейса iproute2 сообщает всегда; MTU конфига
		// необязателен (awg-quick default не выводится), поэтому отсутствие
		// MTU в конфиге не делает состояние неизвестным.
		v.RestartKnown = basic.Address != "" && link.Addr != "" && link.MTU != ""
	} else if errors.Is(lerr, awg.ErrInterfaceAbsent) {
		// Интерфейса нет: это известное состояние (absent), а не «нет опроса»;
		// сравнивать для restart нечего, чип рестарта остаётся unknown.
		v.InterfaceKnown = true
	} else {
		s.log.Warn("link state probe failed",
			"component", "server", "operation", "view", "result", "warn",
			"error", lerr.Error())
	}
	return v, nil
}

// linkDrift — расхождение конфига и живого интерфейса по параметрам класса (б).
func linkDrift(cur Basic, link awg.LinkState) bool {
	drift := false
	if cur.Address != "" && link.Addr != "" && link.Addr != cur.Address {
		drift = true
	}
	// Пустой MTU в конфиге = дефолт awg-quick: ожидаемое значение панели неизвестно,
	// поэтому вывод о расхождении не делается (нет факта — нет утверждения).
	if cur.MTU != "" && link.MTU != "" && link.MTU != cur.MTU {
		drift = true
	}
	return drift
}

// RestartNeeded — применение значений `target` потребует перезапуска
// интерфейса (предупреждение в данных формы, ТЗ §5).
func RestartNeeded(cur, target Basic) bool {
	return cur.Address != target.Address || cur.MTU != target.MTU
}

// BasicInput — поля формы основных параметров + подтверждение перезапуска.
type BasicInput struct {
	Basic
	// RestartAck — подтверждение контролируемого перезапуска интерфейса:
	// изменение Address/MTU требует явного согласия оператора (ТЗ §5).
	RestartAck bool
}

// AdvancedInput — поля формы Advanced-параметров.
type AdvancedInput struct {
	Advanced
	// CompatibilityAck confirms changes to shared packet headers or padding.
	CompatibilityAck bool
}

// ApplyResult — итог применения (для flash/событий/тестов).
type ApplyResult struct {
	// Changed — имена изменённых параметров (языко-нейтральные: "Jc",
	// "ListenPort", "dns", "endpoint") — деталь события.
	Changed []string
	// Restarted — интерфейс был пересоздан (awg-quick down/up).
	Restarted bool
	// RestartParams — параметры класса (б), потребовавшие перезапуска.
	RestartParams []string
}

// Applied — было ли хоть одно изменение.
func (r ApplyResult) Applied() bool { return len(r.Changed) > 0 }

// ApplyBasic — применение основных параметров (классы (б), (а), (в)).
func (s *Service) ApplyBasic(ctx context.Context, in BasicInput) (ApplyResult, error) {
	s.confMu.Lock()
	defer s.confMu.Unlock()

	conf, params, err := s.loadConf()
	if err != nil {
		return ApplyResult{}, err
	}
	cur, err := s.basicOf(params)
	if err != nil {
		return ApplyResult{}, err
	}
	target := Basic{
		ListenPort: strings.TrimSpace(in.ListenPort),
		Address:    strings.TrimSpace(in.Address),
		MTU:        strings.TrimSpace(in.MTU),
		DNS:        strings.TrimSpace(in.DNS),
		Endpoint:   strings.TrimSpace(in.Endpoint),
	}

	if verrs := ValidateBasic(target, cur); len(verrs) > 0 {
		return ApplyResult{}, verrs
	}
	verrs, err := s.validateAddressFree(ctx, conf, cur, target)
	if err != nil {
		return ApplyResult{}, err
	}
	if len(verrs) > 0 {
		return ApplyResult{}, verrs
	}

	confEdits, restartParams := basicEdits(cur, target)
	storeWrites := map[string]string{}
	var changed []string
	if target.DNS != cur.DNS {
		storeWrites[store.KeyServerDNS] = target.DNS
		changed = append(changed, "dns")
	}
	if target.Endpoint != cur.Endpoint {
		storeWrites[store.KeyServerEndpoint] = target.Endpoint
		changed = append(changed, "endpoint")
	}
	for _, e := range confEdits {
		changed = append(changed, e.Key)
	}

	if len(restartParams) > 0 && !in.RestartAck {
		return ApplyResult{}, fieldErrs(FieldRestartAck, CodeRestartAck)
	}
	if len(changed) == 0 {
		return ApplyResult{}, nil
	}

	res := ApplyResult{Changed: changed, RestartParams: restartParams}
	if err := s.commit(ctx, "settings", confEdits, storeWrites, restartParams, changed); err != nil {
		return ApplyResult{}, err
	}
	res.Restarted = len(restartParams) > 0
	return res, nil
}

// validateAddressFree — смена Address не должна занять адрес, занятый
// клиентом (инвариант Этапа 3, обратное направление M1); при равных значениях
// — no-op, иначе занятость действующего адреса блокировала бы правку других
// полей формы. Набор занятых — у владельца аллокатора (clients.UsedIPs, та же
// граница «при успешном опросе», что у Create); confMu удержан → снимок
// конфига/store/опроса согласован (ТЗ §3.4).
func (s *Service) validateAddressFree(ctx context.Context, conf *awg.Conf, cur, target Basic) (ValidationErrors, error) {
	if target.Address == cur.Address {
		return nil, nil
	}
	addr, ok := parseIPv4Prefix(target.Address)
	if !ok {
		return nil, nil // неверный синтаксис уже отклонён ValidateBasic
	}
	used, err := clients.UsedIPs(ctx, s.st, s.rt, s.log, conf, "settings")
	if err != nil {
		return nil, err // сбой чтения store — неожиданный класс (500, §11.2)
	}
	if code := policyAddressFree(addr, used); code != "" {
		return fieldErrs(FieldAddress, code), nil
	}
	return nil, nil
}

// ApplyAdvanced — применение Advanced-параметров: только класс (а), живьём
// через syncconf; состояние целиком в [Interface], commit store не нужен.
func (s *Service) ApplyAdvanced(ctx context.Context, in AdvancedInput) (ApplyResult, error) {
	s.confMu.Lock()
	defer s.confMu.Unlock()

	_, params, err := s.loadConf()
	if err != nil {
		return ApplyResult{}, err
	}
	cur := advancedFrom(params)
	target := trimAdvanced(in.Advanced)
	hpkPresent := strings.TrimSpace(params["HeaderProtectionKey"]) != ""

	if verrs := ValidateAdvanced(target, cur, hpkPresent); len(verrs) > 0 {
		return ApplyResult{}, verrs
	}

	confEdits := advancedEdits(cur, target)
	if len(confEdits) == 0 {
		return ApplyResult{}, nil
	}
	changed := make([]string, 0, len(confEdits))
	for _, e := range confEdits {
		switch e.Key {
		case "S1", "S2", "S3", "S4", "H1", "H2", "H3", "H4":
			if !in.CompatibilityAck {
				return ApplyResult{}, fieldErrs(FieldCompatibilityAck, CodeCompatibilityAck)
			}
		}
		changed = append(changed, e.Key)
	}
	if err := s.commit(ctx, "advanced", confEdits, nil, nil, changed); err != nil {
		return ApplyResult{}, err
	}
	return ApplyResult{Changed: changed}, nil
}

// RegenerateHPK — явная регенерация HeaderProtectionKey (§5.1, §16.9):
// пред-валидация ДО генерации → генерация официальным `awg genkey` → запись в
// [Interface] → syncconf (device-level, применяется живьём) → событие с числом
// клиентов к перевыдаче конфигов. 0 возвращает и при недоступном подсчёте
// (событие hpk_regenerated_count_unknown; вызывающий число не использует).
//
// Ключ ОБЯЗАН совпадать на сторонах: после регенерации все ранее выданные
// клиентские .conf/QR/ссылки устаревают — клиенты обязаны переполучить
// конфиги (закреплено в контракте §12 и в предупреждении UI-слоя).
func (s *Service) RegenerateHPK(ctx context.Context, confirmed bool) (int, error) {
	if !confirmed {
		return 0, ErrHPKConfirm
	}
	s.confMu.Lock()
	defer s.confMu.Unlock()

	conf, err := s.loadConfOnly()
	if err != nil {
		return 0, err
	}
	// §5.1: допустимость/совместимость — ДО генерации и записи. Регенерация
	// задаёт HPK → действующее состояние проверяется Advanced-правилами с
	// hpkPresent=true: политика S1–S4 ≥ 12 живёт только в validate.go.
	cur := advancedFrom(conf.InterfaceParams())
	if verrs := ValidateAdvanced(cur, cur, true); len(verrs) > 0 {
		return 0, verrs
	}
	original := conf.Bytes()

	key, err := s.rt.GenerateHPK(ctx)
	if err != nil {
		return 0, s.fail("hpk_generate", err)
	}
	if err := conf.SetInterfaceParams(awg.InterfaceEdit{
		Key: "HeaderProtectionKey", Value: key,
	}); err != nil {
		return 0, s.fail("hpk_write", err)
	}
	if err := conf.Save(s.confPath); err != nil {
		return 0, s.fail("hpk_write", err)
	}
	if err := s.rt.SyncConf(ctx); err != nil {
		s.rollbackConf(original)
		return 0, s.fail("hpk_apply", err)
	}

	clients, err := s.st.ListClients()
	if err != nil {
		// Ключ уже применен; счётчик — деталь события, сбой чтения не откатывает
		// применение, а число клиентов НЕ выдумывается: «нет данных» ≠ «0» (§3.4).
		s.log.Warn("hpk regeneration: client count unavailable",
			"component", "server", "operation", "hpk_regenerate", "result", "warn",
			"error", err.Error())
		s.emit(store.Event{
			Type:     store.EventHPKRegeneratedCountUnknown,
			Severity: store.SeverityWarning,
			Detail:   noDataMarker,
		})
		s.log.Info("header protection key regenerated",
			"component", "server", "operation", "hpk_regenerate", "result", "ok")
		return 0, nil
	}
	s.emit(store.Event{
		Type:     store.EventHPKRegenerated,
		Severity: store.SeverityWarning,
		Detail:   strconv.Itoa(len(clients)),
	})
	s.log.Info("header protection key regenerated",
		"component", "server", "operation", "hpk_regenerate", "result", "ok",
		"clients_to_reissue", len(clients))
	return len(clients), nil
}

// noDataMarker — маркер «нет данных» в Detail события: неизвестная величина
// не утверждается как факт (§3.4), подставляется в слот %s шаблона.
const noDataMarker = "—"

// commit — единый протокол применения (расширение A7, пакет 4.1):
//
//  1. атомарная запись awg0.conf (tmp + rename, 0600);
//  2. применение: `awg syncconf` для параметров класса (а) либо
//     `awg-quick down/up` для параметров класса (б) — firewall-часть start.sh
//     НЕ выполняется (8 официальных правил не дублируются);
//  3. commit store — изменённые настройки.
//
// Сбой шага 1 — состояние не менялось. Сбой шага 2 — файл откатывается к
// исходным байтам, а после неудачного перезапуска интерфейс поднимается по
// исходному конфигу (компенсация). Сбой шага 3 — файл откатывается И
// применение повторяется на исходных байтах, чтобы вернуть runtime назад.
// Каждый сбой → событие server_apply_failed + ErrMutationFailed (§10).
// Вызывать при уже взятом confMu.
func (s *Service) commit(
	ctx context.Context,
	op string,
	edits []awg.InterfaceEdit,
	storeWrites map[string]string,
	restartParams []string,
	changed []string,
) error {
	needConf := len(edits) > 0
	needRestart := len(restartParams) > 0

	var original []byte
	if needConf {
		conf, err := s.loadConfOnly()
		if err != nil {
			return s.fail(op, err)
		}
		original = conf.Bytes()
		if err := conf.SetInterfaceParams(edits...); err != nil {
			return s.fail(op, err)
		}
		if err := conf.Save(s.confPath); err != nil {
			return s.fail(op, err)
		}
	}

	restarted := false
	switch {
	case needRestart:
		// Класс (б): только пересоздание интерфейса — firewall-часть start.sh
		// НЕ выполняется (8 официальных правил не дублируются).
		if err := s.rt.RestartInterface(ctx); err != nil {
			s.rollbackConf(original)
			if uerr := s.rt.InterfaceUp(ctx); uerr != nil {
				s.log.Error("interface recovery up failed",
					"component", "server", "operation", op, "result", "error",
					"error", uerr.Error())
			}
			return s.fail(op, err)
		}
		restarted = true
	case needConf:
		// Класс (а): официальный syncconf применяет device-level параметры.
		if err := s.rt.SyncConf(ctx); err != nil {
			// Команда не прошла: runtime не менялся — откатываем только файл.
			s.rollbackConf(original)
			return s.fail(op, err)
		}
	}
	// Класс (в) (только dns/endpoint): файл и интерфейс не меняются.

	// Шаг 3: commit store ОДНОЙ транзакцией на батч (инвариант A7) — частичной
	// записи настроек не бывает; при сбое откат файла и возврат runtime назад.
	if len(storeWrites) > 0 {
		if err := s.st.PutSettings(storeWrites); err != nil {
			if needConf {
				s.rollbackConf(original)
			}
			s.reapplyOriginal(ctx, needConf, restarted)
			return s.fail(op, err)
		}
	}

	// Hook восстановления после пересоздания интерфейса (Этап 5, §16.7) —
	// выполняется ПОСЛЕ commit: его отказ не откатывает применённые настройки,
	// но обязан быть виден оператору.
	if restarted && s.afterRestartHook != nil {
		if err := s.afterRestartHook(ctx); err != nil {
			s.emit(store.Event{
				Type:     store.EventServerApplyFailed,
				Severity: store.SeverityError,
				Detail:   "after_restart_hook",
			})
			s.log.Error("after-restart hook failed",
				"component", "server", "operation", op, "result", "error",
				"error", err.Error())
		}
	}

	if len(changed) > 0 {
		s.emit(store.Event{
			Type:     store.EventServerSettingsApplied,
			Severity: store.SeverityInfo,
			Detail:   strings.Join(changed, ","),
		})
	}
	if restarted {
		s.emit(store.Event{
			Type:     store.EventInterfaceRestarted,
			Severity: store.SeverityWarning,
			Detail:   strings.Join(restartParams, ","),
		})
	}
	s.log.Info("server settings applied",
		"component", "server", "operation", op, "result", "ok",
		"changed", strings.Join(changed, ","), "restarted", restarted)
	return nil
}

// reapplyOriginal — возврат runtime к исходным байтам после сбоя commit store.
// restarted — интерфейс уже пересоздавался с НОВЫМ конфигом, поэтому откат
// требует повторного перезапуска; иначе достаточно syncconf.
func (s *Service) reapplyOriginal(ctx context.Context, needConf, restarted bool) {
	if !needConf {
		return // файл не менялся — runtime в исходном состоянии
	}
	var err error
	if restarted {
		err = s.rt.RestartInterface(ctx)
	} else {
		err = s.rt.SyncConf(ctx)
	}
	if err != nil {
		s.log.Error("runtime rollback failed",
			"component", "server", "operation", "rollback", "result", "error",
			"error", err.Error())
	}
}

// rollbackConf перезаписывает файл исходными байтами (атомарно, 0600).
func (s *Service) rollbackConf(original []byte) {
	c, err := awg.ParseConf(original)
	if err != nil {
		s.log.Error("config rollback parse failed",
			"component", "server", "operation", "rollback", "result", "error",
			"error", err.Error())
		return
	}
	if err := c.Save(s.confPath); err != nil {
		s.log.Error("config rollback write failed",
			"component", "server", "operation", "rollback", "result", "error",
			"error", err.Error())
	}
}

// fail — единое событие сбоя применения + лог (без секретов, §13) и
// типизированная ошибка класса «известный операционный сбой» (§11.2).
func (s *Service) fail(op string, cause error) error {
	if cause == nil {
		return nil
	}
	s.emit(store.Event{
		Type:     store.EventServerApplyFailed,
		Severity: store.SeverityError,
		Detail:   op,
	})
	s.log.Error("server settings apply failed",
		"component", "server", "operation", op, "result", "error",
		"error", cause.Error())
	return fmt.Errorf("%w: %w", ErrMutationFailed, cause)
}

// emit — событие журнала best effort: журнал не маскирует исходную ошибку.
func (s *Service) emit(ev store.Event) {
	if err := s.st.AppendEvent(ev, s.now()); err != nil {
		s.log.Warn("event not stored",
			"component", "server", "operation", ev.Type, "result", "warn",
			"error", err.Error())
	}
}

// ---------- чтение состояния ----------

func (s *Service) loadConfOnly() (*awg.Conf, error) {
	conf, err := awg.LoadConf(s.confPath)
	if err != nil {
		if errors.Is(err, awg.ErrConfMissing) {
			return nil, ErrNoConfig
		}
		return nil, err
	}
	return conf, nil
}

func (s *Service) loadConf() (*awg.Conf, map[string]string, error) {
	conf, err := s.loadConfOnly()
	if err != nil {
		return nil, nil, err
	}
	return conf, conf.InterfaceParams(), nil
}

// setting — значение настройки; при отсутствии ключа — fallback (env/дефолт).
// Пустое сохранённое значение считается заданным (явная очистка).
func (s *Service) setting(key, fallback string) (string, error) {
	v, ok, err := s.st.GetSetting(key)
	if err != nil {
		return "", err
	}
	if !ok {
		return fallback, nil
	}
	return v, nil
}

// effectiveDNS — отображаемое значение DNS: сохранённое, иначе дефолты
// официального клиента (awg.DefaultPrimaryDNS/DefaultSecondaryDNS, §11.3).
func (s *Service) effectiveDNS() (string, error) {
	v, err := s.setting(store.KeyServerDNS, "")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(v) == "" {
		return awg.DefaultPrimaryDNS + ", " + awg.DefaultSecondaryDNS, nil
	}
	return v, nil
}

// basicOf — действующие основные параметры: conf (ListenPort/Address/MTU) +
// store (DNS/endpoint с фолбэком на SERVER_ENDPOINT env).
func (s *Service) basicOf(params map[string]string) (Basic, error) {
	dns, err := s.effectiveDNS()
	if err != nil {
		return Basic{}, err
	}
	endpoint, err := s.setting(store.KeyServerEndpoint, s.endpointDefault)
	if err != nil {
		return Basic{}, err
	}
	return Basic{
		ListenPort: strings.TrimSpace(params["ListenPort"]),
		Address:    strings.TrimSpace(params["Address"]),
		MTU:        strings.TrimSpace(params["MTU"]),
		DNS:        dns,
		Endpoint:   endpoint,
	}, nil
}

// advancedFrom — действующие Advanced-параметры из [Interface]; I1–I5 читаются
// по ключу "# I1" (сервер пишет их закомментированными, awgInstaller.cpp:100-104).
func advancedFrom(params map[string]string) Advanced {
	get := func(k string) string { return strings.TrimSpace(params[k]) }
	commented := func(k string) string {
		if v := strings.TrimSpace(params["# "+k]); v != "" {
			return v
		}
		return strings.TrimSpace(params[k])
	}
	return Advanced{
		Jc: get("Jc"), Jmin: get("Jmin"), Jmax: get("Jmax"),
		S1: get("S1"), S2: get("S2"), S3: get("S3"), S4: get("S4"),
		H1: get("H1"), H2: get("H2"), H3: get("H3"), H4: get("H4"),
		I1: commented("I1"), I2: commented("I2"), I3: commented("I3"),
		I4: commented("I4"), I5: commented("I5"),
		HeaderProtectionKey:    get("HeaderProtectionKey"),
		ContentPaddingAddition: get("ContentPaddingAddition"),
		RekeyAfterTime:         get("RekeyAfterTime"),
		RekeyTimeout:           get("RekeyTimeout"),
		RejectAfterTime:        get("RejectAfterTime"),
		KeepaliveTimeout:       get("KeepaliveTimeout"),
		MaxHandshakeAttempts:   get("MaxHandshakeAttempts"),
		RandomTrailers:         get("RandomTrailers"),
		DisableCookies:         get("DisableCookies"),
	}
}

// trimAdvanced — обрезка пробелов у всех полей (нормализация значений формы).
func trimAdvanced(a Advanced) Advanced {
	m := advancedValues(a)
	for k, v := range m {
		m[k] = strings.TrimSpace(v)
	}
	return Advanced{
		Jc: m["Jc"], Jmin: m["Jmin"], Jmax: m["Jmax"],
		S1: m["S1"], S2: m["S2"], S3: m["S3"], S4: m["S4"],
		H1: m["H1"], H2: m["H2"], H3: m["H3"], H4: m["H4"],
		I1: m["I1"], I2: m["I2"], I3: m["I3"], I4: m["I4"], I5: m["I5"],
		HeaderProtectionKey:    m["HeaderProtectionKey"],
		ContentPaddingAddition: m["ContentPaddingAddition"],
		RekeyAfterTime:         m["RekeyAfterTime"],
		RekeyTimeout:           m["RekeyTimeout"],
		RejectAfterTime:        m["RejectAfterTime"],
		KeepaliveTimeout:       m["KeepaliveTimeout"],
		MaxHandshakeAttempts:   m["MaxHandshakeAttempts"],
		RandomTrailers:         m["RandomTrailers"],
		DisableCookies:         m["DisableCookies"],
	}
}

// ---------- диффы ----------

// basicEdits — правки [Interface] и параметры класса (б) (Address/MTU).
func basicEdits(cur, target Basic) (edits []awg.InterfaceEdit, restart []string) {
	if target.ListenPort != cur.ListenPort {
		edits = append(edits, awg.InterfaceEdit{Key: "ListenPort", Value: target.ListenPort})
	}
	if target.Address != cur.Address {
		edits = append(edits, awg.InterfaceEdit{Key: "Address", Value: target.Address})
		restart = append(restart, "Address")
	}
	if target.MTU != cur.MTU {
		// Пустое значение удаляет строку MTU (переход на дефолт awg-quick).
		edits = append(edits, awg.InterfaceEdit{Key: "MTU", Value: target.MTU})
		restart = append(restart, "MTU")
	}
	return edits, restart
}

// advancedEdits — правки Advanced-параметров; I1–I5 пишутся закомментированными
// ("# I1 = …") — официальный формат серверного конфига, НЕ меняется.
func advancedEdits(cur, target Advanced) []awg.InterfaceEdit {
	curVals := advancedValues(cur)
	targetVals := advancedValues(target)
	var edits []awg.InterfaceEdit
	for _, key := range advancedOrder {
		if key == "HeaderProtectionKey" {
			continue // только регенерация
		}
		from, to := curVals[key], targetVals[key]
		if from == to {
			continue
		}
		edits = append(edits, awg.InterfaceEdit{
			Key:       key,
			Value:     to,
			Commented: isIndexedParam(key),
		})
	}
	return edits
}

// isIndexedParam — I1–I5: закомментированные параметры серверного конфига.
func isIndexedParam(key string) bool {
	return len(key) == 2 && key[0] == 'I' && key[1] >= '1' && key[1] <= '5'
}
