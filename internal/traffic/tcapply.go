package traffic

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"amnezia-ui/internal/store"
	"amnezia-ui/internal/tc"
)

// ---------- ожидаемое состояние цепочки ----------

// chainClients — ожидаемый набор tc-цепочки: ВКЛЮЧЁННЫЕ клиенты с заданным
// лимитом (классы выключенных/удалённых клиентов не нужны — их снимает сверка).
// Записи без ClassID (наследие схемы/ручная правка) получают свободный номер.
func (s *Service) chainClients() ([]tc.Client, error) {
	all, err := s.st.ListClients()
	if err != nil {
		return nil, err
	}
	limits, err := s.st.ListLimits()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]store.Limits, len(limits))
	for _, l := range limits {
		byID[l.ClientID] = l
	}

	out := make([]tc.Client, 0, len(all))
	for _, c := range all {
		if !c.Enabled {
			continue
		}
		l, ok := byID[c.ID]
		if !ok || !l.Enabled || (l.DownMbps == 0 && l.UpMbps == 0) {
			continue
		}
		if l.ClassID == 0 {
			if err := s.assignClassID(&l); err != nil {
				return nil, err
			}
		}
		out = append(out, tc.Client{
			VPNIP:    c.VPNIP,
			Minor:    l.ClassID,
			DownMbps: l.DownMbps,
			UpMbps:   l.UpMbps,
		})
	}
	return out, nil
}

// assignClassID — назначить свободный minor HTB (1..0xFFF) и сохранить его в
// записи лимитов: класс и u32-фильтр в ядре адресуются номером, поэтому он
// обязан быть стабилен между операциями и рестартами (0 — не назначен).
// Гонки исключены classMu: bbolt single-writer, процесс панели один.
// Порядок блокировок — tcMu → classMu (assign вызывается из-под tcMu).
func (s *Service) assignClassID(l *store.Limits) error {
	s.classMu.Lock()
	defer s.classMu.Unlock()

	if l.ClassID != 0 {
		return nil
	}
	all, err := s.st.ListLimits()
	if err != nil {
		return err
	}
	used := make(map[uint32]bool, len(all))
	for _, o := range all {
		if o.ClassID != 0 {
			used[o.ClassID] = true
		}
	}
	for id := tc.MinMinor; id <= tc.MaxMinor; id++ {
		if used[id] {
			continue
		}
		l.ClassID = id
		if err := s.st.PutLimits(*l); err != nil {
			return fmt.Errorf("%w: %w", ErrMutationFailed, err)
		}
		return nil
	}
	return ErrClassIDsExhausted
}

// tcTarget — целевое состояние одного клиента: классы создаются только для
// ВКЛЮЧЁННОГО клиента (для выключенного — снятие, ожидаемое состояние пусто).
func tcTarget(vpnip string, minor uint32, l store.Limits, enabled bool) tc.Client {
	t := tc.Client{VPNIP: vpnip, Minor: minor}
	if enabled {
		t.DownMbps, t.UpMbps = l.DownMbps, l.UpMbps
	}
	return t
}

// directionCounts — нужны ли каркасы направлений (HTB на awg0 / ingress+IFB).
func directionCounts(all []tc.Client) (dlAny, ulAny bool) {
	for _, c := range all {
		if c.DownMbps > 0 {
			dlAny = true
		}
		if c.UpMbps > 0 {
			ulAny = true
		}
	}
	return dlAny, ulAny
}

// ---------- применение и сверка ----------

// applyTarget — применить целевое состояние клиента: при существующем каркасе
// точечно (del+add классов одного клиента, чужие не трогаются), иначе — полное
// Restore как ремонт. Сбой после ремонта → ErrMutationFailed: желаемое
// состояние остаётся в store, его доделают старт/hook/тик (§6.4).
func (s *Service) applyTarget(ctx context.Context, id string, target tc.Client) error {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()

	all, err := s.chainClients()
	if err != nil {
		return err
	}
	st, perr := s.tc.Probe(ctx)
	if perr != nil {
		if errors.Is(perr, tc.ErrNoInterface) {
			// Интерфейса нет — штатно: цепочка применится при его возвращении
			// (старт, hook AfterRestart, сверка тика).
			s.log.Info("tc apply deferred until interface returns",
				"component", "traffic", "operation", "limits_apply", "result", "ok",
				"id", id)
			return nil
		}
		return fmt.Errorf("%w: %w", ErrMutationFailed, perr)
	}

	dlAny, ulAny := directionCounts(all)
	if st.Skeleton(dlAny, ulAny) {
		if err := s.tc.ApplyClient(ctx, target); err != nil {
			s.log.Warn("point tc apply failed, restoring chain",
				"component", "traffic", "operation", "limits_apply", "result", "warn",
				"id", id, "error", err.Error())
		} else {
			s.tcState = tcOK
			return nil
		}
	}
	if err := s.tc.Restore(ctx, all); err != nil {
		s.tcApplyFailed(id, "restore", err)
		return fmt.Errorf("%w: %w", ErrMutationFailed, err)
	}
	// Явное применение лимита — не «восстановление»: факт изменения уже в
	// limits_changed/ответе запроса, поэтому tc_restored здесь не пишется
	// (событие зарезервировано за hook'ом/стартом/сверкой — §13.5).
	s.tcState = tcOK
	return nil
}

// ReconcileTC — сверка фактического tc-состояния с ожидаемым и ремонт (§6.4,
// §15.11): закрывает пересоздание awg0 ВНЕ панели (ручной awg-quick down/up),
// выключение/удаление клиента, включение с лимитами и частичные сбои
// применения. Вызывается на каждом тике; недоступный опрос — без выводов и
// событий (отсутствие опроса ≠ отсутствие состояния, §3.4).
func (s *Service) ReconcileTC(ctx context.Context) error {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()

	all, err := s.chainClients()
	if err != nil {
		return err
	}
	st, perr := s.tc.Probe(ctx)
	if perr != nil {
		if errors.Is(perr, tc.ErrUnavailable) && !s.toolingWarned {
			// Одно сообщение на серию: тик повторял бы его каждые 5 секунд.
			s.log.Error("tc tooling unavailable",
				"component", "traffic", "operation", "tc_probe", "result", "error",
				"error", perr.Error())
			s.toolingWarned = true
		}
		return nil
	}
	s.toolingWarned = false

	if ok, reason := st.Matches(all); ok {
		if s.tcState == tcFail && len(all) > 0 {
			// Цепочка вернулась (например, восстановлена вручную) — фиксируем.
			s.emit(store.Event{
				Type:     store.EventTCRestored,
				Severity: store.SeverityInfo,
				Detail:   strconv.Itoa(len(all)),
			})
		}
		s.tcState = tcOK
		return nil
	} else {
		s.log.Info("tc chain drift detected",
			"component", "traffic", "operation", "tc_reconcile", "result", "warn",
			"reason", reason, "clients", len(all))
	}

	if err := s.tc.Restore(ctx, all); err != nil {
		s.tcRestoreFailed("reconcile", err)
		return err
	}
	s.tcRestored(len(all))
	return nil
}

// RestoreAfterRestart — hook server.Options.AfterRestart (§16.7): полное
// восстановление цепочки ПОСЛЕ пересоздания интерфейса. События
// tc_restored/tc_restore_failed пишет сама; отказ возвращается вызывающему:
// server добавляет server_apply_failed(detail=after_restart_hook) и НЕ откатывает
// применённые настройки (заявленная семантика hook'а, §12.3).
func (s *Service) RestoreAfterRestart(ctx context.Context) error {
	return s.restoreChain(ctx, "after_restart")
}

// restoreChain — полное (вос)создание цепочки по store (вызывать с tcMu).
func (s *Service) restoreChain(ctx context.Context, op string) error {
	s.tcMu.Lock()
	defer s.tcMu.Unlock()

	all, err := s.chainClients()
	if err != nil {
		s.tcRestoreFailed(op, err)
		return err
	}
	if err := s.tc.Restore(ctx, all); err != nil {
		s.tcRestoreFailed(op, err)
		return err
	}
	s.tcRestored(len(all))
	s.log.Info("tc chain restored",
		"component", "traffic", "operation", "tc_restore", "result", "ok",
		"op", op, "clients", len(all))
	return nil
}

// ---------- события цепочки (дедуп по переходу состояния, §3.4) ----------

// tcRestored — фактическое (вос)создание цепочки: событие на каждое
// восстановление (самоостановка достигается сходимостью сверки — после
// успеха повторных Restore не требуется).
func (s *Service) tcRestored(count int) {
	s.tcState = tcOK
	if count > 0 {
		s.emit(store.Event{
			Type:     store.EventTCRestored,
			Severity: store.SeverityInfo,
			Detail:   strconv.Itoa(count),
		})
	}
}

// tcRestoreFailed — сбой восстановления цепочки: ровно ОДНО событие на серию
// неудач (тик иначе писал бы его каждые 5 секунд).
func (s *Service) tcRestoreFailed(op string, err error) {
	if s.tcState != tcFail {
		s.emit(store.Event{
			Type:     store.EventTCRestoreFailed,
			Severity: store.SeverityError,
			Detail:   op,
		})
	}
	s.tcState = tcFail
	s.log.Error("tc chain restore failed",
		"component", "traffic", "operation", "tc_restore", "result", "error",
		"op", op, "error", err.Error())
}

// tcApplyFailed — сбой применения лимита клиенту (после неудачного ремонта):
// тот же переход-дедуп, опера — «restore»/«apply».
func (s *Service) tcApplyFailed(id, op string, err error) {
	if s.tcState != tcFail {
		s.emit(store.Event{
			Type:     store.EventTCApplyFailed,
			Severity: store.SeverityError,
			ClientID: id,
			Detail:   op,
		})
	}
	s.tcState = tcFail
	s.log.Error("tc apply failed",
		"component", "traffic", "operation", "limits_apply", "result", "error",
		"id", id, "op", op, "error", err.Error())
}

// emit — событие журнала best effort: журнал не маскирует исходную ошибку.
func (s *Service) emit(ev store.Event) {
	if err := s.st.AppendEvent(ev, s.now()); err != nil {
		s.log.Warn("event not stored",
			"component", "traffic", "operation", ev.Type, "result", "warn",
			"error", err.Error())
	}
}
