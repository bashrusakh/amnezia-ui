package panel

import (
	"errors"

	"amnezia-ui/internal/awg"
	"amnezia-ui/internal/clients"
	"amnezia-ui/internal/store"
)

// envErrorKey — environment-классы ошибок (пакет 6.1d, принятое решение
// Этапа 4) → ключ переводимого сообщения вместо голого 500 (контракт §11.2:
// классы валидация / известные операционные / неожиданные).
//
// Порядок: более специфичные классы раньше общих — цепочки вида
// failApply("%w: %w", ErrMutationFailed, cause) несут и причину, и класс
// сбоя; сообщение причины (например битый конфиг) точнее «применение
// не удалось». Каждый ключ есть в ОБОИХ каталогах i18n; тексты не содержат
// путей и содержимого (ТЗ §13) — детали остаются в логе. Распознанный класс
// причины «интерфейс недоступен» (clients.ErrInterfaceUnavailable) называет
// КЛАСС причины (решение пользователя), но не несёт сырых деталей команды.
func envErrorKey(err error) string {
	switch {
	case errors.Is(err, awg.ErrKeygen):
		return "err.keygen"
	case errors.Is(err, awg.ErrServerKeysMissing):
		return "err.server_keys_missing"
	case errors.Is(err, awg.ErrConfFormat):
		return "err.conf_format"
	case errors.Is(err, store.ErrRead):
		return "err.store_read"
	case errors.Is(err, clients.ErrInterfaceUnavailable):
		return "err.apply_failed_interface_unavailable"
	default:
		return ""
	}
}
