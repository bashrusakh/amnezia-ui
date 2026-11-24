package traffic

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"amnezia-ui/internal/store"
)

// LimitsInput — поля формы лимитов скорости (строки; пусто = 0 = без лимита).
type LimitsInput struct {
	DownMbps string
	UpMbps   string
}

// QuotaInput — поля формы квоты: LimitGB пусто/«0» = без квоты.
type QuotaInput struct {
	LimitGB string
	Period  string // daily | monthly | none
}

// limitsSeam — тестовый шов (S6-2): вызывается между проверкой GetClient и
// записью PutLimits — детерминированная гонка удаления клиента; в проде nil
// (как quotaSeam). Пакет не использует t.Parallel.
var limitsSeam func()

// SetLimits — изменение лимитов скорости клиента (§6.1):
//
//  1. валидация (до записи);
//  2. commit store одной транзакцией (PutLimits), ClassID назначается один раз;
//  3. событие limits_changed (Detail — «down/up» Мбит/с);
//  4. применение к ядру: точечное (del+add класса одного клиента) при
//     существующем каркасе, иначе полное Restore; неудача → ремонт Restore,
//     при отказе ремонта — ErrMutationFailed (желаемое состояние в store, тик
//     и рестарт продолжат лечение).
//
// Изменение НЕ пересоздаёт клиента: конфиг/ключи/peer не трогаются (§6.1).
func (s *Service) SetLimits(ctx context.Context, id string, in LimitsInput) error {
	down, errs := parseRate("down_mbps", in.DownMbps)
	up, upErrs := parseRate("up_mbps", in.UpMbps)
	if len(errs)+len(upErrs) > 0 {
		return append(errs, upErrs...)
	}

	client, found, err := s.st.GetClient(id)
	if err != nil {
		return err
	}
	if !found {
		return store.ErrClientNotFound
	}
	if limitsSeam != nil {
		limitsSeam()
	}

	cur, _, err := s.st.GetLimits(id)
	if err != nil {
		return err
	}
	next := store.Limits{
		ClientID: id,
		DownMbps: down,
		UpMbps:   up,
		Enabled:  down > 0 || up > 0,
		ClassID:  cur.ClassID,
	}
	if next.Enabled && next.ClassID == 0 {
		if err := s.assignClassID(&next); err != nil {
			return err
		}
	}
	if cur.DownMbps == next.DownMbps && cur.UpMbps == next.UpMbps &&
		cur.Enabled == next.Enabled && cur.ClassID == next.ClassID {
		return nil // повтор без изменений — no-op (без событий и применения)
	}

	if err := s.st.PutLimits(next); err != nil {
		return fmt.Errorf("%w: %w", ErrMutationFailed, err)
	}
	s.emit(store.Event{
		Type:     store.EventLimitsChanged,
		Severity: store.SeverityInfo,
		ClientID: id,
		Detail:   fmt.Sprintf("%d/%d", next.DownMbps, next.UpMbps),
	})

	target := tcTarget(client.VPNIP, next.ClassID, next, client.Enabled)
	if err := s.applyTarget(ctx, id, target); err != nil {
		return err
	}
	s.log.Info("client limits changed",
		"component", "traffic", "operation", "limits", "result", "ok",
		"id", id, "down_mbps", next.DownMbps, "up_mbps", next.UpMbps)
	return nil
}

// quotaSeam — тестовый шов (F4): вызывается между решением и коммитом
// квоты (в проде nil). Детерминированно моделирует гонку RMW против
// ApplyTick: тест выполняет тик внутри шва и проверяет отсутствие потери
// дельты. Пакет не использует t.Parallel — шову не с чем гоняться.
var quotaSeam func()

// SetQuota — изменение квоты клиента (§6.2): лимит в GB (десятичный 10^9) и
// период. Пустой лимит снимает квоту (накопление used сохраняется как
// статистика, принудительные флаги гасятся; доступ клиента НЕ меняется — его
// возвращает ручное восстановление либо явное включение, §6.2).
//
// Смена ПЕРИОДА начинает новый период (PeriodStart=now, warned/restored
// гасятся, used сохраняется — счётчики не трогаются); смена только лимита
// сохраняет период и накопление. Превышение после занижения лимита отсекает
// ближайший тик (условие отключения оценивается каждый тик).
func (s *Service) SetQuota(_ context.Context, id string, in QuotaInput) error {
	limit, period, err := parseQuota(in)
	if err != nil {
		return err
	}

	client, found, err := s.st.GetClient(id)
	if err != nil {
		return err
	}
	if !found {
		return store.ErrClientNotFound
	}
	_ = client

	// Read-modify-write квоты ОДНОЙ транзакцией store (F4): параллельный
	// ApplyTick не может вклиниться между чтением и записью и потерять
	// дельту/флаги. quotaSeam — детерминированный шов гонки для теста (в
	// проде nil).
	if quotaSeam != nil {
		quotaSeam()
	}
	changed := false
	err = s.st.UpdateQuota(id, func(q *store.Quota, existed bool) (bool, error) {
		if limit == 0 && !existed {
			return false, nil // квоты и не было — снимать нечего
		}
		cur := *q
		next := cur
		next.ClientID = id
		next.LimitBytes = limit

		switch {
		case limit == 0:
			next.LimitBytes, next.Period = 0, store.QuotaPeriodNone
			next.Warned, next.AutoDisabled, next.Restored = false, false, false
		case !existed:
			next.Period = period
			next.PeriodStart = s.now()
			next.UsedRX, next.UsedTX = 0, 0
			next.Warned, next.AutoDisabled, next.Restored = false, false, false
		case period != cur.Period:
			// Новая периодическая политика — новый период; used сохраняется
			// (счётчики не трогаются), пороги пересчитываются заново.
			next.Period = period
			next.PeriodStart = s.now()
			next.Warned, next.Restored = false, false
		default:
			next.Period = period
		}

		if existed && quotaEqual(cur, next) {
			return false, nil // no-op
		}
		*q = next
		changed = true
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMutationFailed, err)
	}
	if !changed {
		return nil // no-op
	}
	s.log.Info("client quota changed",
		"component", "traffic", "operation", "quota", "result", "ok",
		"id", id, "limit_bytes", limit, "period", period)
	return nil
}

// quotaEqual — полное сравнение записей (без побочных эффектов).
func quotaEqual(a, b store.Quota) bool {
	return a.LimitBytes == b.LimitBytes && a.Period == b.Period &&
		a.PeriodStart.Equal(b.PeriodStart) && a.UsedRX == b.UsedRX &&
		a.UsedTX == b.UsedTX && a.Warned == b.Warned &&
		a.AutoDisabled == b.AutoDisabled && a.Restored == b.Restored
}

// RestoreAccess — ручное восстановление доступа после исчерпания квоты
// (§6.2): возвращает peer и снимает блокировку квоты ЕДИНЫМ путём обычного
// включения (семантика — в clients.SetEnabled, F1): auto_disabled снимается,
// restored выставляется, только если объём ВСЁ ЕЩЁ исчерпан (гистерезис до
// конца периода), счётчики НЕ трогаются; событие client_restored пишет
// включение. Повтор без изменений — no-op (идемпотентно). RMW квоты здесь
// НЕ делается — мутация идёт одной транзакцией внутри SetEnabled (F4).
func (s *Service) RestoreAccess(ctx context.Context, id string) error {
	client, found, err := s.st.GetClient(id)
	if err != nil {
		return err
	}
	if !found {
		return store.ErrClientNotFound
	}
	q, hasQuota, err := s.st.GetQuota(id)
	if err != nil {
		return err
	}

	needUnblock := hasQuota && q.AutoDisabled
	if !needUnblock && client.Enabled {
		return nil // уже восстановлено
	}
	if err := s.cl.SetEnabled(ctx, id, true); err != nil {
		return err // clients фиксирует config_apply_failed сам
	}
	s.log.Info("client access restored",
		"component", "traffic", "operation", "quota_restore", "result", "ok",
		"id", id, "was_auto_disabled", needUnblock)
	return nil
}

// ---------- валидация ----------

// parseRate — «» → 0; целое 0..MaxRateMbps; иначе FieldErrors (§11.2).
func parseRate(field, raw string) (int, FieldErrors) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > MaxRateMbps {
		return 0, fieldErrs(field, "err.form")
	}
	return n, nil
}

// parseQuota — лимит в GB (десятичный) и период. Пустой/нулевой лимит → 0
// (без квоты), период нормализуется в none.
func parseQuota(in QuotaInput) (limitBytes uint64, period string, err error) {
	raw := strings.TrimSpace(in.LimitGB)
	if raw == "" || raw == "0" || raw == "0.0" {
		return 0, store.QuotaPeriodNone, nil
	}
	gb, perr := strconv.ParseFloat(raw, 64)
	if perr != nil || math.IsNaN(gb) || gb <= 0 || gb > MaxQuotaGB {
		return 0, "", fieldErrs("quota_gb", "err.form")
	}
	switch strings.TrimSpace(in.Period) {
	case store.QuotaPeriodDaily, store.QuotaPeriodMonthly, store.QuotaPeriodNone:
		period = strings.TrimSpace(in.Period)
	default:
		code := "err.form"
		if strings.TrimSpace(in.Period) == "" {
			code = "err.required"
		}
		return 0, "", fieldErrs("period", code)
	}
	return uint64(math.Round(gb * GBBytes)), period, nil
}

// IsValidation — валидационный класс (HTTP → 200 с Errors формы, §11.2).
func IsValidation(err error) bool {
	var fe FieldErrors
	return errors.As(err, &fe)
}
